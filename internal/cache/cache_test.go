package cache

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/domain"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func files(c *Cache) []string {
	entries, _ := os.ReadDir(c.dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func readAll(t *testing.T, r audio.Reader) string {
	t.Helper()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("чтение: %v", err)
	}
	return string(data)
}

// readWithin читает n байт и падает, если чтение не вернулось за timeout.
func readWithin(t *testing.T, r audio.Reader, n int, timeout time.Duration) string {
	t.Helper()
	buf := make([]byte, n)
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(r, buf); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("чтение: %v", err)
		}
	case <-time.After(timeout):
		t.Fatalf("чтение %d байт не вернулось за %v", n, timeout)
	}
	return string(buf)
}

// isBlocked — чтение n байт не возвращается за timeout (ждёт данные).
func isBlocked(r audio.Reader, n int, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		io.CopyN(io.Discard, r, int64(n)) //nolint:errcheck
		close(done)
	}()
	select {
	case <-done:
		return false
	case <-time.After(timeout):
		return true
	}
}

var song = domain.Track{ID: "d7", FileName: "Песня.FLAC", MIME: "audio/x-flac", Size: 6}

// whole скачивает файл целиком одним куском.
func whole(data string) Downloader {
	return func(_ context.Context, dst io.WriterAt) error {
		_, err := dst.WriteAt([]byte(data), 0)
		return err
	}
}

// Неудачный перенос скачанного файла во финальное имя — Windows не даёт
// двигать файл, который держит открытым играющее чтение — не должен
// превращаться в ошибку загрузки: трек доигрывает до конца, а перенос
// повторяется, когда читатели закрываются. Иначе каждая играющая после
// докачки секунда кончалась бы перескоком на следующий трек.
func TestRenameFailureKeepsReading(t *testing.T) {
	c, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	written := make(chan struct{}) // файл записан целиком
	release := make(chan struct{}) // можно заканчивать загрузку
	download := func(ctx context.Context, dst io.WriterAt) error {
		if _, err := dst.WriteAt([]byte("123456"), 0); err != nil {
			return err
		}
		close(written)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}
	var attempts atomic.Int32
	c.rename = func(from, to string) error {
		if attempts.Add(1) == 1 { // первая попытка: играющее чтение держит файл
			return errors.New("нарушение совместного доступа")
		}
		return os.Rename(from, to)
	}
	f, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Open() // читатель открывается раньше конца загрузки
	if err != nil {
		t.Fatal(err)
	}
	<-written
	close(release)
	<-f.Done()
	if err := f.Err(); err != nil {
		t.Fatalf("неудачный перенос не должен портить загрузку: %v", err)
	}
	if got := readAll(t, r); got != "123456" {
		t.Errorf("после неудачного переноса прочитано %q", got)
	}
	r.Close()
	f.Release() // читателей больше нет: отложенный перенос должен удаться
	if !c.Has(song) {
		t.Error("после закрытия читателей файл не перенесён во финальное имя")
	}
	if attempts.Load() != 2 {
		t.Errorf("попыток переноса %d, ожидалось 2", attempts.Load())
	}
}

func TestGetReady(t *testing.T) {
	c, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	downloads := 0
	download := func(ctx context.Context, dst io.WriterAt) error {
		downloads++
		return whole("123456")(ctx, dst)
	}
	var progress []float64
	f, err := c.Get(context.Background(), song, download, func(p float64) { progress = append(progress, p) })
	if err != nil {
		t.Fatal(err)
	}
	<-f.Done()
	if f.Err() != nil || !c.Has(song) || filepath.Base(c.Path(song)) != "d7.flac" {
		t.Fatalf("после загрузки: err %v, в кэше %v, путь %s", f.Err(), c.Has(song), c.Path(song))
	}
	if len(progress) == 0 || progress[len(progress)-1] != 1 {
		t.Errorf("прогресс %v: последнее значение должно быть 1", progress)
	}

	// Готовый файл отдаётся без загрузки и сразу открытым до конца.
	f2, err := c.Get(context.Background(), song, download, nil)
	if err != nil || downloads != 1 {
		t.Fatalf("второй запрос должен браться из кэша: загрузок %d, err %v", downloads, err)
	}
	select {
	case <-f2.Done():
	default:
		t.Error("готовый файл должен быть сразу Ready")
	}
	r, err := f2.Open()
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r); got != "123456" {
		t.Errorf("прочитано %q", got)
	}
	r.Close()
}

// TestGetStreams: файл читают, пока он качается; читателю отдаётся только
// готовое подряд — часть, пришедшая раньше начала файла, не видно.
func TestGetStreams(t *testing.T) {
	c, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second := make(chan struct{})  // вторая часть записана
	release := make(chan struct{}) // можно писать начало файла
	download := func(ctx context.Context, dst io.WriterAt) error {
		if _, err := dst.WriteAt([]byte("56"), 4); err != nil {
			return err
		}
		close(second)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		_, err := dst.WriteAt([]byte("1234"), 0)
		return err
	}
	f, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Release()
	<-second
	select {
	case <-f.Done():
		t.Fatal("загрузка ещё идёт")
	default:
	}
	r, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	if n := r.Size(); n != 6 {
		t.Errorf("Size() = %d: окончательный размер известен заранее", n)
	}
	probe, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	if !isBlocked(probe, 1, 150*time.Millisecond) {
		t.Error("начало файла ещё не скачано, а чтение не ждало")
	}
	probe.Close()

	close(release)
	if got := readWithin(t, r, 6, 3*time.Second); got != "123456" {
		t.Errorf("прочитано %q, ожидалось 123456", got)
	}
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("за концом файла %v, ожидался EOF", err)
	}
	<-f.Done()
	if f.Err() != nil {
		t.Fatal(f.Err())
	}
	r.Close()
}

// TestGetJoins: повторный запрос того же трека присоединяется к идущей загрузке.
func TestGetJoins(t *testing.T) {
	c, _ := Open(t.TempDir())
	release := make(chan struct{})
	downloads := 0
	download := func(ctx context.Context, dst io.WriterAt) error {
		downloads++
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return whole("123456")(ctx, dst)
	}
	a, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	<-a.Done()
	<-b.Done()
	if downloads != 1 || a.Err() != nil || b.Err() != nil {
		t.Errorf("загрузок %d, ошибки %v / %v", downloads, a.Err(), b.Err())
	}
}

// TestGetAbandoned: от файла отказались до конца загрузки — она прерывается
// и не оставляет после себя ничего.
func TestGetAbandoned(t *testing.T) {
	c, _ := Open(t.TempDir())
	stopped := make(chan struct{})
	download := func(ctx context.Context, dst io.WriterAt) error {
		dst.WriteAt([]byte("12"), 0) //nolint:errcheck
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	f, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Release()
	f.Release() // повторный отказ безвреден
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("освобожденный файл не остановил загрузку")
	}
	<-f.Done()
	if f.Err() == nil || c.Has(song) || len(files(c)) != 0 {
		t.Errorf("после отказа: err %v, в кэше %v, файлы %v", f.Err(), c.Has(song), files(c))
	}
}

// TestGetCancelled: отмена ctx равносильна Release.
func TestGetCancelled(t *testing.T) {
	c, _ := Open(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	download := func(ctx context.Context, dst io.WriterAt) error {
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	if _, err := c.Get(ctx, song, download, nil); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("отмена ctx не остановила загрузку")
	}
}

// TestGetFailed: сорвавшаяся загрузка сообщает ошибку и ждущим читателям.
func TestGetFailed(t *testing.T) {
	c, _ := Open(t.TempDir())
	boom := errors.New("сеть")
	release := make(chan struct{})
	download := func(ctx context.Context, dst io.WriterAt) error {
		dst.WriteAt([]byte("12"), 0) //nolint:errcheck
		<-release
		return boom
	}
	f, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	if got := readWithin(t, r, 2, time.Second); got != "12" {
		t.Fatalf("прочитано %q", got)
	}
	errs := make(chan error, 1)
	go func() {
		buf := make([]byte, 4)
		_, err := r.Read(buf)
		errs <- err
	}()
	close(release)
	select {
	case err := <-errs:
		if !errors.Is(err, boom) {
			t.Errorf("читатель получил %v, ожидалась ошибка загрузки", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("читатель не узнал о сорвавшейся загрузке")
	}
	<-f.Done()
	if !errors.Is(f.Err(), boom) || c.Has(song) || len(files(c)) != 0 {
		t.Errorf("после сбоя: err %v, в кэше %v, файлы %v", f.Err(), c.Has(song), files(c))
	}
}

// TestReaderClosed: закрытие читателя прерывает ждущее чтение.
func TestReaderClosed(t *testing.T) {
	c, _ := Open(t.TempDir())
	download := func(ctx context.Context, _ io.WriterAt) error {
		<-ctx.Done()
		return ctx.Err()
	}
	f, _ := c.Get(context.Background(), song, download, nil)
	r, _ := f.Open()
	errs := make(chan error, 1)
	go func() {
		buf := make([]byte, 4)
		_, err := r.Read(buf)
		errs <- err
	}()
	time.Sleep(50 * time.Millisecond)
	r.Close()
	select {
	case err := <-errs:
		if !errors.Is(err, os.ErrClosed) {
			t.Errorf("после закрытия читатель получил %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("закрытие не разбудило ждущее чтение")
	}
	f.Release()
}

func TestTrim(t *testing.T) {
	c, _ := Open(t.TempDir())
	old := time.Now().Add(-time.Hour)
	for name, content := range map[string]string{"d1.mp3": "12345", "d2.mp3": "1234", "d3.mp3": "12"} {
		write(t, filepath.Join(c.dir, name), content)
	}
	os.Chtimes(filepath.Join(c.dir, "d1.mp3"), old, old)
	os.Chtimes(filepath.Join(c.dir, "d2.mp3"), old.Add(time.Minute), old.Add(time.Minute))

	if err := c.Trim(7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.dir, "d1.mp3")); !os.IsNotExist(err) {
		t.Error("самый старый файл должен быть удалён первым")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "d2.mp3")); err != nil {
		t.Error("свежие файлы должны остаться")
	}
	if size := c.Size(); size != 6 {
		t.Errorf("размер кэша %d, ожидалось 6", size)
	}
	if err := c.Clear(filepath.Join(c.dir, "d3.mp3")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(files(c), ","); got != "d3.mp3" {
		t.Errorf("после очистки остались %q, ожидался только играющий файл", got)
	}
}

// TestPartsBelongsToTransfers: недокачанный файл — собственность идущей
// загрузки: его не трогают ни вытеснение, ни очистка кэша, а остался бы от
// прошлых запусков — удаляется при открытии кэша.
func TestPartsBelongsToTransfers(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "d9.mp3.part"), "x")
	c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "d9.mp3.part")); !os.IsNotExist(err) {
		t.Error("файл прерванной загрузки должен удаляться при открытии кэша")
	}

	release := make(chan struct{})
	download := func(ctx context.Context, dst io.WriterAt) error {
		dst.WriteAt([]byte("12"), 0) //nolint:errcheck
		<-release
		return whole("123456")(ctx, dst)
	}
	f, err := c.Get(context.Background(), song, download, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetLimit(6) // сохранённый файл помещается в предел
	for _, trim := range []func() error{func() error { return c.Trim(1) }, func() error { return c.Clear("") }} {
		if err := trim(); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(files(c), ""); !strings.HasSuffix(got, ".part") {
		t.Fatalf("файл идущей загрузки удалён: %v", files(c))
	}
	close(release)
	<-f.Done()
	if f.Err() != nil || !c.Has(song) {
		t.Errorf("загрузка после очистки кэша: %v", f.Err())
	}
}

// eventually ждёт, пока условие не станет истинным (подгонка кэша идёт
// уже после того, как файл объявлен готовым).
func eventually(t *testing.T, ok func() bool) bool {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if ok() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return ok()
}

// TestSetLimit: после сохранённой загрузки кэш подгоняется под предел —
// уходит самый давно не звучавший файл.
func TestSetLimit(t *testing.T) {
	c, _ := Open(t.TempDir())
	d1 := filepath.Join(c.dir, "d1.mp3")
	write(t, d1, "12345")
	c.SetLimit(12) // помещаются ровно два файла
	f, err := c.Get(context.Background(), song, whole("123456"), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-f.Done()
	if got := strings.Join(files(c), ","); got != "d1.mp3,d7.flac" {
		t.Fatalf("файлы %q", got)
	}
	now := time.Now()
	os.Chtimes(d1, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	os.Chtimes(c.Path(song), now.Add(-time.Hour), now.Add(-time.Hour))

	another := domain.Track{ID: "d9", FileName: "x.mp3", MIME: "audio/mpeg", Size: 6}
	f, err = c.Get(context.Background(), another, whole("654321"), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-f.Done()
	if ok := eventually(t, func() bool { return strings.Join(files(c), ",") == "d7.flac,d9.mp3" }); !ok {
		t.Errorf("после третьей загрузки остались %q: самым старым был d1.mp3", files(c))
	}
}
