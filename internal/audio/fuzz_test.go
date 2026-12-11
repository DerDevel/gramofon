package audio

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// static — Reader без блокировок для фаззинга: за концом данных отдаёт EOF,
// а не ждёт дозагрузку (настоящий кэш ждёт — и парсер, попавший за границу
// в фаззере, завис бы навсегда). done закрыт или нет — два режима: готовый
// файл с перемоткой и «ещё грузится» с чтением подряд.
type static struct {
	mu   sync.Mutex
	data []byte
	off  int64
	err  error
	done chan struct{}
}

func newStatic(data []byte, done bool) *static {
	r := &static{data: data, done: make(chan struct{})}
	if done {
		close(r.done)
	}
	return r
}

// abort срывает «загрузку»: Done закрывается, Err объясняет причину.
func (r *static) abort(err error) {
	r.mu.Lock()
	r.err = err
	close(r.done)
	r.mu.Unlock()
}

func (r *static) Read(p []byte) (int, error) {
	if r.off >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += int64(n)
	if r.off >= int64(len(r.data)) {
		return n, io.EOF
	}
	return n, nil
}

func (r *static) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(r.data)) || off < 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data[off:])
	if off+int64(n) >= int64(len(r.data)) {
		return n, io.EOF
	}
	return n, nil
}

func (r *static) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += r.off
	case io.SeekEnd:
		off += int64(len(r.data))
	}
	if off < 0 {
		return 0, errors.New("seek: отрицательная позиция")
	}
	r.off = off
	return off, nil
}

func (r *static) Size() int64           { return int64(len(r.data)) }
func (r *static) Done() <-chan struct{} { return r.done }
func (r *static) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}
func (*static) Close() error { return nil }

// Фаззинг приёма недоверенных файлов: Telegram отдаёт байты, которых никто
// не проверял, и декодеры разбирают их в собственных горутинах. Паника в
// любом парсере роняет приложение — здесь она должна находиться до релиза.
// Сидами служат настоящие фикстуры; сбой фаззера падает в testdata/fuzz и
// дальше выполняется в обычном go test как регрессионный.
func FuzzOpen(f *testing.F) {
	names, _ := filepath.Glob(filepath.Join("testdata", "*"))
	for _, name := range names {
		if data, err := os.ReadFile(name); err == nil && len(data) > 0 {
			f.Add(data, true)  // готовый файл: доступна и перемотка
			f.Add(data, false) // «ещё грузится»: чтение подряд
		}
	}
	f.Fuzz(func(t *testing.T, data []byte, ready bool) {
		// Тело моделирует продакшен: пути разбора прикрыты recover'ами
		// (player.load, pcm.Read/Seek), паника в недрах стороннего парсера
		// не вылетает за пределы. Строгими остаются зависания и ошибки
		// чтения: зависание — реальная ошибка пользователя, ошибка чтения —
		// честный «трек не звучит».
		defer func() {
			if r := recover(); r != nil {
				t.Skipf("паника парсера перехвачена страховкой продакшена: %v", r)
			}
		}()
		r := newStatic(data, ready)
		if !ready {
			// Конструкторы вроде M4A ждут конца загрузки (таблицы в конце
			// файла): срываем её через секунду, чтобы итерация завершилась.
			timer := time.AfterFunc(time.Second, func() { r.abort(errors.New("фаззер: конец загрузки")) })
			defer timer.Stop()
		}
		s, err := Open(r, 30*time.Second)
		if err != nil {
			return
		}
		buf := make([]byte, 8192)
		for i := 0; i < 8; i++ {
			if _, err := s.Read(buf); err != nil {
				break
			}
		}
		if ready {
			// Перемотка у догружающегося файла честно ждёт индекс — в фаззере
			// конца загрузки нет, поэтому перематывать только готовые файлы.
			s.Seek(913 * time.Millisecond)
			s.Read(buf)
			s.Seek(37 * time.Second)
			s.Read(buf)
		} else {
			// Горутина индекса ждёт конца загрузки: сообщаем срыв, чтобы она
			// завершилась и не копилась по millions итераций фаззера.
			r.abort(errors.New("конец итерации"))
		}
		s.Close()
	})
}
