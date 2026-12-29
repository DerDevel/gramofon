// Package cache — локальный кэш аудиофайлов. Скачанный трек не качается
// повторно; когда место кончается, удаляются самые давно не звучавшие.
//
// Файл трека можно получить, не дожидаясь конца загрузки: Get сразу отдаёт
// File, а его читатель — то, что уже скачано подряд от начала файла.
package cache

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/domain"
)

// partSuffix — расширение недокачанного файла: такой файл не считается готовым,
// а оставшийся от прошлых запусков удаляется при открытии кэша.
const partSuffix = ".part"

type Cache struct {
	dir string
	mu  sync.Mutex
	// live — загрузки, которые идут прямо сейчас; по ним же повторные запросы
	// присоединяются к уже начатой загрузке.
	live map[string]*transfer
	// pending — удачно скачанные файлы, чей перенос во финальное имя
	// откладывался из-за открытых читателей (Windows).
	pending map[*transfer]struct{}
	// rename — как переименовывать файлы: замена в тестах.
	rename func(from, to string) error
	limit  atomic.Int64
}

// Open создаёт каталог кэша.
func Open(dir string) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &Cache{dir: dir, live: map[string]*transfer{}, pending: map[*transfer]struct{}{}, rename: os.Rename}
	c.dropInterrupted()
	return c, nil
}

// dropInterrupted убирает файлы загрузок, прерванных в прошлый раз.
func (c *Cache) dropInterrupted() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), partSuffix) {
			os.Remove(filepath.Join(c.dir, e.Name())) //nolint:errcheck // неудалившийся остаток уберётся в следующий раз
		}
	}
}

func (c *Cache) Path(t domain.Track) string {
	return filepath.Join(c.dir, t.ID+t.Ext())
}

// Dir — каталог кэша.
func (c *Cache) Dir() string { return c.dir }

// Has проверяет, что файл уже лежит целиком.
func (c *Cache) Has(t domain.Track) bool {
	info, err := os.Stat(c.Path(t))
	return err == nil && (t.Size <= 0 || info.Size() >= t.Size)
}

// Downloader качает файл трека в dst — по частям и не обязательно по порядку.
type Downloader func(ctx context.Context, dst io.WriterAt) error

// Get находит готовый файл трека или начинает его загрузку — и сразу
// возвращает File: играть можно, не дожидаясь конца. Повторный Get того же
// трека присоединяется к идущей загрузке. progress, если он задан, получает
// долю скачанного (0…1); для готового файла — сразу 1.
//
// File держат, пока он нужен; отмена ctx равносильна Release. Последний
// освободивший прерывает ставшую никому не нужной загрузку.
func (c *Cache) Get(ctx context.Context, t domain.Track, download Downloader, progress func(float64)) (*File, error) {
	path := c.Path(t)
	if c.Has(t) {
		now := time.Now()
		os.Chtimes(path, now, now) //nolint:errcheck // время доступа нужно только для вытеснения
		if progress != nil {
			progress(1)
		}
		return &File{path: path, done: finished}, nil
	}
	c.mu.Lock()
	tr := c.live[t.ID]
	if tr == nil {
		var err error
		if tr, err = c.startLocked(t, download); err != nil {
			c.mu.Unlock()
			return nil, err
		}
	}
	c.mu.Unlock()
	f := &File{ctx: ctx, tr: tr, done: tr.done, slot: tr.watch(progress)}
	tr.hold()
	if ctx.Done() != nil {
		go func() {
			<-ctx.Done()
			f.Release()
		}()
	}
	return f, nil
}

// startLocked заводит загрузку; c.mu удерживается.
func (c *Cache) startLocked(t domain.Track, download Downloader) (*transfer, error) {
	tmp, err := os.CreateTemp(c.dir, t.ID+".*"+partSuffix)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	tr := &transfer{
		c: c, t: t, ctx: ctx, cancel: cancel,
		f: tmp, path: tmp.Name(),
		done: make(chan struct{}), notify: make(chan struct{}),
	}
	c.live[t.ID] = tr
	go tr.run(download)
	return tr, nil
}

// SetLimit задаёт предел размера кэша: после каждой сохранённой загрузки кэш
// подгоняется под него.
func (c *Cache) SetLimit(limit int64) { c.limit.Store(limit) }

// trim подгоняет кэш под предел, если он задан.
func (c *Cache) trim() {
	if limit := c.limit.Load(); limit > 0 {
		_ = c.Trim(limit)
	}
}

// Trim удаляет самые давно не использованные файлы, пока суммарный размер
// не уложится в limit.
func (c *Cache) Trim(limit int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	files, err := c.stored()
	if err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		total += f.info.Size()
	}
	slices.SortFunc(files, func(a, b entry) int { return a.info.ModTime().Compare(b.info.ModTime()) })
	for _, f := range files {
		if total <= limit {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.info.Size()
		}
	}
	return nil
}

// Size — сколько места занимает кэш.
func (c *Cache) Size() int64 {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			total += info.Size()
		}
	}
	return total
}

// Clear удаляет все готовые файлы, кроме keep: он ещё нужен плееру.
func (c *Cache) Clear(keep string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	files, err := c.stored()
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.path != keep {
			if err := os.Remove(f.path); err != nil {
				return err
			}
		}
	}
	return nil
}

type entry struct {
	path string
	info os.FileInfo
}

// stored — готовые файлы кэша. Недокачанные (*.part) в перечень не входят:
// их пишут идущие загрузки, а оставшиеся от прошлых запусков убраны при
// открытии кэша. c.mu удерживается.
func (c *Cache) stored() ([]entry, error) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return nil, err
	}
	var files []entry
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || strings.HasSuffix(e.Name(), partSuffix) {
			continue
		}
		files = append(files, entry{filepath.Join(c.dir, e.Name()), info})
	}
	return files, nil
}

// CachedTrack — файл трека, лежащий в кэше целиком.
type CachedTrack struct {
	ID   string    // идентификатор трека (имя файла без расширения)
	Size int64     // байт в файле
	At   time.Time // когда файл последний раз менялся
}

// List перечисляет треки, лежащие в кэше целиком, — новые загрузки первыми.
// Недокачанные (*.part) в перечень не входят.
func (c *Cache) List() []CachedTrack {
	entries, err := c.stored()
	if err != nil {
		return nil
	}
	out := make([]CachedTrack, 0, len(entries))
	for _, e := range entries {
		id := strings.TrimSuffix(filepath.Base(e.path), filepath.Ext(e.path))
		if id == "" {
			continue
		}
		out = append(out, CachedTrack{ID: id, Size: e.info.Size(), At: e.info.ModTime()})
	}
	slices.SortFunc(out, func(a, b CachedTrack) int { return b.At.Compare(a.At) })
	return out
}

// File — файл трека из кэша: готовый целиком или ещё загружающийся.
type File struct {
	ctx  context.Context
	tr   *transfer // nil, если файл был готов заранее
	path string
	done <-chan struct{}
	slot int // место среди подписанных на прогресс загрузки; -1, если не подписан

	mu       sync.Mutex
	released bool
}

// finished — уже закрытый канал: для готового файла Done выполнено с самого начала.
var finished = func() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

// Open открывает файл для чтения. Читатель догружающегося файла отдаёт то,
// что готово, и ждёт остального; Close читателя освобождает файл.
func (f *File) Open() (audio.Reader, error) {
	if f.tr == nil {
		return audio.OpenFile(f.path)
	}
	fl, err := f.tr.open()
	if err != nil {
		return nil, err
	}
	f.tr.hold()
	return &Reader{tr: f.tr, ctx: f.ctx, f: fl, closed: make(chan struct{})}, nil
}

// Done закрывается, когда файл готов целиком; если загрузка сорвалась,
// Err сообщает почему.
func (f *File) Done() <-chan struct{} { return f.done }

func (f *File) Err() error {
	if f.tr == nil {
		return nil
	}
	return f.tr.state().err
}

// Release отказывается от файла; повторный вызов ничего не делает.
func (f *File) Release() {
	if f.tr == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.released {
		return
	}
	f.released = true
	f.tr.unwatch(f.slot)
	f.tr.release()
}

var errNegativeOffset = errors.New("отрицательное смещение")

// Reader — читатель файла из кэша; он же audio.Reader. Отдаёт то, что готово
// подряд, а на границе ждёт, пока загрузка продвинется. Ошибкой чтение
// заканчивается, если загрузка сорвалась, читателя закрыли или отменили ctx.
type Reader struct {
	tr     *transfer
	ctx    context.Context
	f      *os.File
	off    atomic.Int64
	closed chan struct{}
	once   sync.Once
	err    error
}

// await ждёт, пока будут готовы байты от начала файла до upto (не включая),
// либо пока загрузка закончится — тогда данных может и не быть.
func (r *Reader) await(upto int64) error {
	for {
		st := r.tr.state()
		if st.err != nil {
			return st.err
		}
		if st.ready >= min(upto, st.size) || st.over {
			return nil
		}
		select {
		case <-st.next:
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-r.closed:
			return os.ErrClosed
		}
	}
}

// Read читает не дальше границы, до которой файл скачан подряд.
func (r *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	off := r.off.Load()
	if err := r.await(off + 1); err != nil {
		return 0, err
	}
	st := r.tr.state()
	if off >= st.ready { // загрузка кончилась, а дальше файла нет
		return 0, io.EOF
	}
	n, err := r.f.ReadAt(p[:min(int64(len(p)), st.ready-off)], off)
	r.off.Add(int64(n))
	return n, err
}

// ReadAt, как всякий io.ReaderAt, либо читает всё, либо объясняет ошибкой,
// почему меньше: за границей готового он ждёт данные.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if off < 0 {
		return 0, errNegativeOffset
	}
	if err := r.await(off + int64(len(p))); err != nil {
		return 0, err
	}
	st := r.tr.state()
	if off >= st.ready {
		return 0, io.EOF
	}
	n, err := r.f.ReadAt(p[:min(int64(len(p)), st.ready-off)], off)
	if err == nil && n < len(p) {
		err = io.EOF
	}
	return n, err
}

// Seek только запоминает позицию: ждать данных будет первое же чтение.
func (r *Reader) Seek(off int64, whence int) (int64, error) {
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = r.off.Load()
	case io.SeekEnd:
		base = r.Size()
	default:
		return 0, os.ErrInvalid
	}
	if base+off < 0 {
		return 0, errNegativeOffset
	}
	r.off.Store(base + off)
	return base + off, nil
}

func (r *Reader) Size() int64           { return r.tr.state().size }
func (r *Reader) Done() <-chan struct{} { return r.tr.done }
func (r *Reader) Err() error            { return r.tr.state().err }

// Close освобождает файл даже при чтении, которое ждёт данные: то вернётся
// с ошибкой. Повторный вызов ничего не делает.
func (r *Reader) Close() error {
	r.once.Do(func() {
		close(r.closed)
		r.err = r.f.Close()
		r.tr.release()
	})
	return r.err
}
