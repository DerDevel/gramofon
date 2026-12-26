package player

import (
	"slices"
	"testing"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/domain"
	"gramofon/internal/loudness"
)

// TestRadioContinuesQueue: когда очередь проиграна, она продолжается тем,
// что вернул поставщик; когда поставщик иссяк — остановка как раньше.
func TestRadioContinuesQueue(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(2), 0)
	waitState(t, c, Playing)
	calls := 0
	c.SetRadio(func(seed domain.Track, q []domain.Track) []domain.Track {
		calls++
		if calls == 1 {
			return queue("r1", "r2")
		}
		return nil
	})
	var heard []string
	for range 4 {
		s := endTrack(t, c, out)
		if s.State == Stopped {
			break
		}
		heard = append(heard, s.Track.ID)
	}
	if !slices.Equal(heard, []string{"d2", "r1", "r2"}) {
		t.Fatalf("радио: %v, ожидались d2, r1, r2", heard)
	}
	if calls != 2 {
		t.Errorf("поставщик звали %d раз, ожидалось 2", calls)
	}
}

// TestRadioShuffleOrder: радио работает и в перемешивании — новая партия
// вводится в порядок, как обычное добавление в конец.
func TestRadioShuffleOrder(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetShuffle(true)
	c.Play(tracks(5), 0)
	waitState(t, c, Playing)
	c.SetRadio(func(seed domain.Track, q []domain.Track) []domain.Track {
		return queue("r1", "r2", "r3", "r4", "r5")
	})
	heard := []string{c.Status().Track.ID}
	for range 9 {
		s := endTrack(t, c, out)
		if s.State == Stopped {
			break
		}
		heard = append(heard, s.Track.ID)
	}
	// За раунд звучали и свои, и радио-треки — все разные.
	if unique(heard) != len(heard) {
		t.Errorf("радио в перемешивании дало повтор: %v", heard)
	}
	if !slices.Contains(heard, "r5") {
		t.Errorf("радио-треки не прозвучали: %v", heard)
	}
}

// TestRadioSeedIsCurrent: поставщик получает играющий трек как сид.
func TestRadioSeedIsCurrent(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(2), 1)
	waitState(t, c, Playing)
	var got domain.Track
	c.SetRadio(func(seed domain.Track, q []domain.Track) []domain.Track {
		got = seed
		return nil
	})
	endTrack(t, c, out) // d2 кончился, очередь проиграна — зовётся поставщик
	if got.ID != "d2" {
		t.Errorf("поставщику пришёл сид %s, ожидался играющий d2", got.ID)
	}
}

// stubLoudness — наблюдатель за вызовами нормализации.
type stubLoudness struct {
	wrapped  []string
	measured []string
}

func (l *stubLoudness) Wrap(s audio.Stream, id string) audio.Stream {
	l.wrapped = append(l.wrapped, id)
	return s
}

func (l *stubLoudness) Measure(id string, f loudness.File) {
	l.measured = append(l.measured, id)
}

// TestLoudnessWiring: потоки оборачиваются множителем, скачанные файлы
// дозамеряются.
func TestLoudnessWiring(t *testing.T) {
	stub := &stubLoudness{}
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetLoudness(stub)
	c.Play(tracks(2), 0)
	waitState(t, c, Playing)
	endTrack(t, c, out)
	waitFor(t, func() bool {
		return slices.Contains(stub.wrapped, "d2") &&
			slices.Contains(stub.measured, "d1") && slices.Contains(stub.measured, "d2")
	}, "плеер не обернул и не намерил потоки")
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(what)
}
