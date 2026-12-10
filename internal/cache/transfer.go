package cache

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"sync"

	"gramofon/internal/domain"
)

// transfer — одна загрузка файла. Части файла прибывают не по порядку,
// поэтому помимо записанного известно, сколько готово подряд от начала:
// только это и можно отдавать читателю.
type transfer struct {
	c      *Cache
	t      domain.Track
	ctx    context.Context
	cancel context.CancelFunc
	f      *os.File
	done   chan struct{} // закрывается, когда загрузка закончилась — удачно или нет

	mu       sync.Mutex
	path     string // временный файл; после успеха — место в кэше
	holders  int    // кому нужен файл: получившие File и открытые читатели; сама загрузка — нет
	spans    []span // готовые интервалы файла
	written  int64  // скачано байт, в любом порядке
	err      error
	over     bool
	notify   chan struct{}   // закрывается при каждом изменении состояния
	watchers []func(float64) // подписанные на прогресс; nil на месте отпавших
}

// span — готовый интервал файла: [from, to).
type span struct{ from, to int64 }

// snapshot — состояние загрузки в один момент.
type snapshot struct {
	ready int64 // готово подряд от начала файла
	size  int64 // окончательный размер, если известен, иначе сколько готово
	err   error
	over  bool
	next  <-chan struct{} // закроется, когда состояние изменится
}

func (tr *transfer) state() snapshot {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	s := snapshot{ready: tr.readyLocked(), err: tr.err, over: tr.over, next: tr.notify}
	if s.size = tr.t.Size; s.size <= 0 {
		s.size = s.ready
	}
	return s
}

// WriteAt получает очередную часть файла от загрузчика.
func (tr *transfer) WriteAt(p []byte, off int64) (int, error) {
	n, err := tr.f.WriteAt(p, off)
	tr.mu.Lock()
	tr.written += int64(n)
	tr.addLocked(off, off+int64(n))
	if total := tr.t.Size; total > 0 {
		share := min(float64(tr.written)/float64(total), 1)
		for _, watch := range tr.watchers {
			if watch != nil {
				watch(share)
			}
		}
	}
	tr.wakeLocked()
	tr.mu.Unlock()
	return n, err
}

// addLocked добавляет готовый интервал и пересчитывает, сколько готово подряд;
// mu удерживается.
func (tr *transfer) addLocked(from, to int64) {
	if to <= from {
		return
	}
	tr.spans = append(tr.spans, span{from, to})
	slices.SortFunc(tr.spans, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	merged := tr.spans[:0]
	for _, s := range tr.spans {
		if n := len(merged); n > 0 && s.from <= merged[n-1].to {
			merged[n-1].to = max(merged[n-1].to, s.to)
		} else {
			merged = append(merged, s)
		}
	}
	tr.spans = merged
}

func (tr *transfer) readyLocked() int64 {
	if len(tr.spans) > 0 && tr.spans[0].from == 0 {
		return tr.spans[0].to
	}
	return 0
}

// wakeLocked будит ждущих читателей; mu удерживается.
func (tr *transfer) wakeLocked() {
	close(tr.notify)
	tr.notify = make(chan struct{})
}

// run качает файл, пока он нужен хоть кому-то, и прибирает за собой.
func (tr *transfer) run(download Downloader) {
	err := download(tr.ctx, tr)
	if err == nil {
		final := tr.c.Path(tr.t)
		if rerr := tr.c.rename(tr.path, final); rerr == nil {
			tr.mu.Lock()
			tr.path = final
			tr.mu.Unlock()
		} else {
			// Windows не переименует файл, который держит открытым играющее
			// чтение (Linux свободно двигает открытые файлы). Данные целы
			// во временном файле — загрузка удалась, а перенос повторится,
			// когда читатели закроются; иначе каждая играющая после
			// докачки секунда кончалась бы перескоком на следующий трек.
			tr.c.postpone(tr)
		}
	}
	tr.mu.Lock()
	tr.err, tr.over = err, true
	close(tr.done)
	tr.wakeLocked()
	tr.watchers = nil
	path := tr.path
	tr.mu.Unlock()
	_ = tr.f.Close()
	if err != nil {
		os.Remove(path) //nolint:errcheck // неудалившийся остаток уберётся при следующем запуске
	}
	tr.c.forget(tr)
	if err == nil {
		tr.c.trim()
	}
}

// open открывает файл для читателя. Если его как раз переименовали из
// временного в готовый, первого открытия не хватает — путь читается заново.
func (tr *transfer) open() (*os.File, error) {
	var last error
	for range 2 {
		tr.mu.Lock()
		path := tr.path
		tr.mu.Unlock()
		f, err := os.Open(path) //nolint:gosec // путь строит кэш
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			return f, err
		}
		last = err
	}
	return nil, last
}

func (tr *transfer) hold() {
	tr.mu.Lock()
	tr.holders++
	tr.mu.Unlock()
}

// release отказывается от файла; когда он больше никому не нужен, загрузка
// прерывается.
func (tr *transfer) release() {
	tr.mu.Lock()
	tr.holders--
	idle := tr.holders <= 0
	orphan := idle && !tr.over
	tr.mu.Unlock()
	if orphan {
		tr.cancel()
		return
	}
	if idle {
		tr.c.settle(tr) // дескриптор этого чтения мог держать отложенный перенос
	}
}

// watch подписывает функцию на долю скачанного и возвращает её место среди
// подписанных — его показывает unwatch. Если загрузка уже закончилась удачно,
// функция сразу получает 1 и места не занимает.
func (tr *transfer) watch(fn func(float64)) int {
	if fn == nil {
		return -1
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.over {
		if tr.err == nil {
			fn(1)
		}
		return -1
	}
	tr.watchers = append(tr.watchers, fn)
	return len(tr.watchers) - 1
}

// unwatch снимает подписку с места slot (-1 — подписки не было).
func (tr *transfer) unwatch(slot int) {
	if slot < 0 {
		return
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if slot < len(tr.watchers) {
		tr.watchers[slot] = nil
	}
}

// forget убирает закончившуюся загрузку из числа идущих.
func (c *Cache) forget(tr *transfer) {
	c.mu.Lock()
	if c.live[tr.t.ID] == tr {
		delete(c.live, tr.t.ID)
	}
	c.mu.Unlock()
}

// postpone запоминает перенос удачно скачанного файла, который не удался
// из-за открытых читателей (Windows), чтобы повторить его, когда они закроются.
func (c *Cache) postpone(tr *transfer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending[tr] = struct{}{}
}

// settle повторяет отложенный перенос; вызывается, когда у файла не осталось
// читателей.
func (c *Cache) settle(tr *transfer) {
	c.mu.Lock()
	_, waits := c.pending[tr]
	c.mu.Unlock()
	if waits && tr.moveToFinal() {
		c.mu.Lock()
		delete(c.pending, tr)
		c.mu.Unlock()
	}
}

// moveToFinal переносит файл во финальное имя, если ещё не переносил. Ошибка
// означает, что файл держат открытым, — попытка повторится при следующем
// settle.
func (tr *transfer) moveToFinal() bool {
	final := tr.c.Path(tr.t)
	tr.mu.Lock()
	path := tr.path
	tr.mu.Unlock()
	if path == final {
		return true
	}
	if err := tr.c.rename(path, final); err != nil {
		return false
	}
	tr.mu.Lock()
	tr.path = final
	tr.mu.Unlock()
	return true
}
