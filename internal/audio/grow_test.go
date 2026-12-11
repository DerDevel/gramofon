package audio

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sync"
	"testing"
	"time"
)

// trickle — файл, который догружается по частям: отдаёт только начало,
// а чтение дальше ждёт, пока тест не откроет остальное (grow, finish).
type trickle struct {
	data []byte
	mu   sync.Mutex
	off  int64
	open int64 // сколько байт от начала уже доступно
	done chan struct{}
	wake chan struct{} // закрывается, когда доступное выросло
	err  error         // не nil — загрузка сорвалась
}

func newTrickle(data []byte, open int64) *trickle {
	return &trickle{data: data, open: open, done: make(chan struct{}), wake: make(chan struct{})}
}

// grow открывает первые open байт файла.
func (t *trickle) grow(open int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.open = open
	close(t.wake)
	t.wake = make(chan struct{})
}

// finish открывает весь файл: как будто загрузка дошла до конца.
func (t *trickle) finish() {
	t.grow(int64(len(t.data)))
	t.mu.Lock()
	close(t.done)
	t.mu.Unlock()
}

// abort срывает загрузку: Done закрывается, Err объясняет причину.
func (t *trickle) abort(err error) {
	t.mu.Lock()
	t.err = err
	close(t.done)
	t.mu.Unlock()
}

func (t *trickle) Read(p []byte) (int, error) {
	t.mu.Lock()
	for len(p) > 0 && t.off >= t.open && !isReady(t) {
		wake := t.wake
		t.mu.Unlock()
		<-wake
		t.mu.Lock()
	}
	end := min(t.open, int64(len(t.data)))
	n := copy(p, t.data[t.off:min(end, t.off+int64(len(p)))])
	t.off += int64(n)
	t.mu.Unlock()
	if n < len(p) && t.off >= int64(len(t.data)) {
		return n, io.EOF
	}
	return n, nil
}

// ReadAt, как у настоящего ReaderAt, либо читает всё, либо объясняет ошибкой
// почему меньше: чтение за границей готового ждёт данные.
func (t *trickle) ReadAt(p []byte, off int64) (int, error) {
	t.mu.Lock()
	for len(p) > 0 && off+int64(len(p)) > t.open && !isReady(t) {
		wake := t.wake
		t.mu.Unlock()
		<-wake
		t.mu.Lock()
	}
	end := min(t.open, int64(len(t.data)))
	n := copy(p, t.data[off:min(end, off+int64(len(p)))])
	t.mu.Unlock()
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (t *trickle) Seek(off int64, whence int) (int64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += t.off
	case io.SeekEnd:
		off += t.Size()
	}
	t.off = off
	return off, nil
}

func (t *trickle) Size() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if isReady(t) {
		return int64(len(t.data))
	}
	return t.open
}

func (t *trickle) Done() <-chan struct{} { return t.done }
func (t *trickle) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}
func (t *trickle) Close() error { return nil }

// within запускает read и падает, если тот не закончился за timeout:
// чтение догружающегося файла не должно ждать больше, чем открыто.
func within(t *testing.T, what string, timeout time.Duration, read func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- read() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(timeout):
		stacks := &bytes.Buffer{}
		_ = pprof.Lookup("goroutine").WriteTo(stacks, 1)
		t.Fatalf("%s: чтение не вернулось за %v — ждало конца загрузки\n%s", what, timeout, stacks.String())
	}
}

// TestPlayWhileLoading: каждый декодер играет начало догружающегося файла,
// не дожидаясь конца, и выдаёт ровно тот же звук, что и при готовом файле.
func TestPlayWhileLoading(t *testing.T) {
	files := []string{
		"tone-cbr-44k.mp3", "tone-vbr-44k.mp3",
		"tone-16-44k.flac", "tone-44k.wav",
		"tone-44k.ogg",
	}
	for _, name := range files {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			full, err := openTest(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			want := decode(t, full)
			full.Close()

			// Открыт только первый кусок — больше четверти секунды звука; у Vorbis
			// заголовки занимают большую часть короткого файла, ему оставляем больше.
			open := int64(len(data)) * 3 / 5
			if filepath.Ext(name) == ".ogg" {
				open = int64(len(data)) * 9 / 10
			}
			tr := newTrickle(data, open)
			s, err := Open(tr, 2*time.Second)
			if err != nil {
				t.Fatal("открытие догружающегося файла: ", err)
			}
			defer s.Close()

			head := make([]byte, BytesPerSec/4)
			within(t, "чтение начала", 3*time.Second, func() error { _, err := io.ReadFull(s, head); return err })
			if !bytes.Equal(head, want[:len(head)]) {
				t.Error("начало догружающегося файла звучит не так, как готовый")
			}
			if err := s.Seek(time.Second); !errors.Is(err, ErrLoading) {
				t.Errorf("перемотка, пока файл грузится: %v, ожидалось ErrLoading", err)
			}

			tr.finish()
			rest := make([]byte, len(want)-len(head))
			within(t, "чтение после конца загрузки", 5*time.Second, func() error { _, err := io.ReadFull(s, rest); return err })
			if first, count, peak := diffStats(rest, want[len(head):]); count != 0 {
				t.Errorf("после окончания загрузки звук отличается от готового файла: первого отличия %d байт, всего %d, макс. %d",
					first, count, peak)
			}

			// Индекс (точная длина и перемотка) появляется, когда файл готов.
			deadline := time.Now().Add(5 * time.Second)
			for s.Len() < 1900*time.Millisecond && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if d := s.Len(); d < 1900*time.Millisecond || d > 2100*time.Millisecond {
				t.Fatalf("Len() после загрузки %v, ожидалось около 2 с", d)
			}
			within(t, "перемотка", 5*time.Second, func() error { return s.Seek(time.Second) })
			got := decode(t, s)
			if d := time.Duration(len(got)) * time.Second / BytesPerSec; d < 900*time.Millisecond || d > 1100*time.Millisecond {
				t.Errorf("после перемотки на 1 с осталось %v звука", d)
			}
			checkTone(t, "после перемотки", got)
		})
	}
}

// diffStats — где и насколько два сигнала расходятся: индекс первого отличия,
// число отличающихся байт и наибольшая разница.
func diffStats(a, b []byte) (first, count, peak int) {
	first = -1
	for i := range min(len(a), len(b)) {
		if d := max(int(a[i])-int(b[i]), int(b[i])-int(a[i])); d != 0 {
			if first < 0 {
				first = i
			}
			count++
			peak = max(peak, d)
		}
	}
	return first, count, peak
}

// TestReadAtWaits: чтение по смещению за границей готового ждёт данные.
func TestReadAtWaits(t *testing.T) {
	tr := newTrickle([]byte("0123456789"), 4)
	go func() {
		time.Sleep(50 * time.Millisecond)
		tr.grow(9)
	}()
	buf := make([]byte, 6)
	within(t, "чтение с ожиданием", 3*time.Second, func() error {
		if _, err := tr.ReadAt(buf, 3); err != nil {
			return err
		}
		if string(buf) != "345678" {
			return errors.New("прочитано " + string(buf))
		}
		return nil
	})
}

// Сорвавшаяся загрузка не должна ронять приложение: горутина индекса у MP3
// и Vorbis получала nil вместо декодера и звала у него Length — SIGSEGV
// (паника 2026-12-11: трек пропустили, пока он ещё докачивался, и загрузка
// отменилась). Теперь индекс честно признаётся негодным: перемотка у такого
// трека не заработает, но играть он играет.
func TestBuildIndexOnAbortedDownload(t *testing.T) {
	t.Run("MP3", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("testdata", "tone-cbr-44k.mp3"))
		if err != nil {
			t.Fatal(err)
		}
		r := newTrickle(data, int64(len(data))) // байты есть, загрузка не завершена
		s, err := newMP3(r)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		r.abort(errors.New("загрузка сорвалась"))
		waitFailed(t, &s.mu, &s.failed)
	})
	t.Run("Vorbis", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("testdata", "tone-44k.ogg"))
		if err != nil {
			t.Fatal(err)
		}
		r := newTrickle(data, int64(len(data)))
		s, err := newVorbis(r)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		r.abort(errors.New("загрузка сорвалась"))
		waitFailed(t, &s.mu, &s.failed)
	})
}

// waitFailed ждёт, пока горутина индекса выставит failed.
func waitFailed(t *testing.T, mu *sync.Mutex, failed *bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := *failed
		mu.Unlock()
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("после срыва загрузки индекс не признан негодным")
}
