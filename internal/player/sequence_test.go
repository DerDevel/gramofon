package player

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

// bytesStream — поток из готовых байт; помнит, закрыли ли его.
type bytesStream struct {
	data   []byte
	off    int
	closed bool
}

func (s *bytesStream) Read(p []byte) (int, error) {
	if s.closed {
		return 0, os.ErrClosed
	}
	if s.off >= len(s.data) {
		return 0, io.EOF
	}
	n := copy(p, s.data[s.off:])
	s.off += n
	return n, nil
}

func (s *bytesStream) Seek(time.Duration) error { return nil }
func (s *bytesStream) Len() time.Duration       { return 0 }
func (s *bytesStream) Close() error             { s.closed = true; return nil }

// TestSequencePromotesQueued: поток, стоявший следующим, ставят текущим —
// он остаётся живым: закрой его устройство (как прочий снятый), и трек,
// выбранный вручную, молчал бы.
func TestSequencePromotesQueued(t *testing.T) {
	a, b := &bytesStream{data: []byte("AAAA")}, &bytesStream{data: []byte("BBBB")}
	s := sequence{cur: a, next: b}
	old, queued := s.swap(b) // то, что делает SetSource
	if old != nil {
		old.Close()
	}
	if queued != nil {
		queued.Close()
	}
	if a == nil || !a.closed {
		t.Error("прежде играющий трек должны закрыть")
	}
	if queued != nil || b.closed {
		t.Fatalf("поставленный трек становится текущим: закрывать его нельзя (queued = %v)", queued)
	}
	buf := make([]byte, 4)
	if n, err := s.Read(buf); n != 4 || string(buf) != "BBBB" {
		t.Fatalf("после постановки прочитано %d байт %q, err %v", n, buf[:n], err)
	}
}

// blockingStream — трек, который ждёт данные, пока его не закроют.
type blockingStream struct{ closed chan struct{} }

func (s *blockingStream) Read([]byte) (int, error) {
	<-s.closed
	return 0, os.ErrClosed
}

func (s *blockingStream) Seek(time.Duration) error { return nil }
func (s *blockingStream) Len() time.Duration       { return 0 }
func (s *blockingStream) Close() error             { close(s.closed); return nil }

// TestSequenceChainsNext: поставленный трек звучит сразу за текущим, без
// тишины между ними, и каждый конец трека устройство сообщает по разу.
func TestSequenceChainsNext(t *testing.T) {
	a, b := &bytesStream{data: []byte("AAAA")}, &bytesStream{data: []byte("BBBB")}
	ended := make(chan End, 2)
	s := sequence{cur: a, next: b, ended: func(e End) { ended <- e }}

	buf := make([]byte, 8)
	// Поток сообщает о конце отдельным чтением: в этот момент устройство
	// переходит к следующему треку — и тот идёт сразу, без тишины.
	var got []byte
	for range 3 {
		n, err := s.Read(buf)
		if err != nil {
			t.Fatalf("чтение: %v", err)
		}
		got = append(got, buf[:n]...)
	}
	if string(got) != "AAAABBBB" {
		t.Fatalf("прочитано %q, ожидалось AAAABBBB без паузы", got)
	}
	if pos := s.position(); pos != 4 {
		t.Errorf("позиция %d: у нового трека она считается заново", pos)
	}
	// Конец второго трека — и дальше тишина (она заполняет буфер целиком).
	n := 0
	for range 2 {
		var err error
		if n, err = s.Read(buf); err != nil {
			t.Fatalf("чтение: %v", err)
		}
		if !bytes.Equal(buf[:n], make([]byte, n)) {
			t.Fatalf("за последним треком должна идти тишина, а прочитано %q", buf[:n])
		}
	}
	if n != len(buf) {
		t.Errorf("тишина должна заполнять буфер целиком, а записано %d байт", n)
	}
	chained := 0
	for range 2 {
		select {
		case e := <-ended:
			if e.Err != nil {
				t.Errorf("конец трека — не ошибка, а сообщили %v", e.Err)
			}
			if e.Chained {
				chained++
			}
		case <-time.After(3 * time.Second):
			t.Fatal("устройство не сообщило о конце трека")
		}
	}
	// Первый трек устройство сменило на поставленный, второй — на тишину.
	if chained != 1 {
		t.Errorf("%d концов из двух объявлены переходом на следующий трек", chained)
	}
}

// TestSequenceSwapWhileBlocked: трек меняют, пока чтение ждёт данные, —
// смена не ждёт чтения, а его устаревший результат не звучит.
func TestSequenceSwapWhileBlocked(t *testing.T) {
	old := &blockingStream{closed: make(chan struct{})}
	fresh := &bytesStream{data: []byte("NEW!")}
	s := sequence{cur: old, ended: func(End) {}}

	type result struct {
		n   int
		buf []byte
	}
	done := make(chan result, 1)
	go func() {
		buf := make([]byte, 8)
		n, _ := s.Read(buf)
		done <- result{n, buf}
	}()
	time.Sleep(50 * time.Millisecond) // чтение точно ждёт данные
	stale, _ := s.swap(fresh)
	stale.Close()

	select {
	case r := <-done:
		if string(r.buf[:r.n]) != "NEW!" {
			t.Errorf("прочитано %q: устаревшее чтение не должно попадать в звук", r.buf[:r.n])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("смена трека не разблокировала чтение")
	}
}

// TestSequenceSetNextReplaces: новый поставленный трек сменяет прежний.
func TestSequenceSetNextReplaces(t *testing.T) {
	first, second := &bytesStream{data: []byte("1")}, &bytesStream{data: []byte("2")}
	s := sequence{}
	if old := s.setNext(first); old != nil {
		t.Error("поставленного трека не было")
	}
	if old := s.setNext(second); old != first {
		t.Error("setNext должен возвращать прежний поставленный трек")
	}
}
