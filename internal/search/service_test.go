package search

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"gramofon/internal/domain"
	"gramofon/internal/query"
)

type fakeProvider struct {
	global    func(q string) []domain.Track
	globalErr error
	in        func(src domain.Source, q string) ([]domain.Track, error)

	mu    sync.Mutex
	calls []string
}

func (f *fakeProvider) SearchGlobal(_ context.Context, q string, _ int) ([]domain.Track, error) {
	f.record("global")
	return f.global(q), f.globalErr
}

func (f *fakeProvider) SearchIn(_ context.Context, src domain.Source, q string, _ int) ([]domain.Track, error) {
	f.record(src.Title)
	return f.in(src, q)
}

func (f *fakeProvider) MusicPage(context.Context, domain.Source, int, int) ([]domain.Track, int, error) {
	return nil, 0, nil
}

func (f *fakeProvider) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
}

func track(id, title, artist string, d time.Duration, src domain.Source) domain.Track {
	return domain.Track{ID: id, Title: title, Artist: artist, Duration: d, Source: src}
}

var (
	saved   = domain.Source{Kind: domain.SourceSaved, Title: "Избранное"}
	channel = domain.Source{ID: 1, Kind: domain.SourceChannel, Title: "Канал"}
	user    = domain.Source{ID: 2, Kind: domain.SourceUser, Title: "Аня"}
)

func TestSearchMergesAndRanks(t *testing.T) {
	p := &fakeProvider{
		global: func(string) []domain.Track {
			return []domain.Track{
				track("d1", "Кино — Пачка сигарет", "Кино", 4*time.Minute, channel),
				track("d2", "Пачка сигарет (cover)", "Группа", 3*time.Minute, user),
				track("d3", "Пачка сигарет", "Кино", 20*time.Second, channel), // обрывок
			}
		},
		in: func(src domain.Source, _ string) ([]domain.Track, error) {
			if src.Kind == domain.SourceSaved {
				// Тот же документ, что d1, но в «Избранном» — ему и отдадим приоритет.
				return []domain.Track{track("d1", "Кино — Пачка сигарет", "Кино", 4*time.Minute, saved)}, nil
			}
			return []domain.Track{track("d4", "Пачка сигарет", "Кино", 4*time.Minute, user)}, nil
		},
	}
	var partials [][]domain.Track
	got, err := New(p, nil).Search(context.Background(), "пачка сигарет", []domain.Source{saved, user},
		func(ts []domain.Track) { partials = append(partials, ts) })
	if err != nil {
		t.Fatal(err)
	}

	// Точное совпадение названия выше, среди равных — длиннее; d1 без повтора,
	// обрывок d3 в конце.
	if ids := keys(got); !slices.Equal(ids, []string{"d4", "d2", "d1", "d3"}) {
		t.Errorf("порядок %v", ids)
	}
	if got[2].Source.Kind != domain.SourceSaved {
		t.Errorf("d1 должен остаться из «Избранного», источник %+v", got[2].Source)
	}
	if len(partials) != 3 {
		t.Errorf("%d промежуточных результатов, ожидалось по одному на источник", len(partials))
	}
	for _, p := range partials {
		if len(p) > len(got) {
			t.Errorf("промежуточный результат больше итогового: %d > %d", len(p), len(got))
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.calls) != 3 {
		t.Errorf("запросов %d, ожидалось 3 (глобальный + 2 источника)", len(p.calls))
	}
}

func TestRankFiltersAndOrders(t *testing.T) {
	tracks := []domain.Track{
		track("d1", "Волна", "Мумий Тролль", 4*time.Minute, channel),
		track("d2", "На волнах", "Someone", 4*time.Minute, channel),  // «волна» внутри названия
		track("d3", "Северный свет", "Кино", 4*time.Minute, channel), // не подходит
		track("d4", "Волна", "Другой", 10*time.Second, channel),      // короткая — ниже
		track("d5", "Волна", "Кино", 4*time.Minute, saved),           // равный счёт, источник лучше
	}
	got := Rank(query.Tokens("волна"), slices.Values(tracks))
	if ids := keys(got); !slices.Equal(ids, []string{"d5", "d1", "d2", "d4"}) {
		t.Errorf("порядок %v", ids)
	}
	got = Rank(query.Tokens("волна кино"), slices.Values(tracks))
	if ids := keys(got); !slices.Equal(ids, []string{"d5"}) {
		t.Errorf("оба слова должны находиться: %v", ids)
	}
	if got = Rank(nil, slices.Values(tracks)); len(got) != 5 {
		t.Errorf("пустой запрос пропускает всё, получили %d", len(got))
	}
}

func TestSearchToleratesFailures(t *testing.T) {
	boom := errors.New("flood wait")
	nothing := func(string) []domain.Track { return nil }
	p := &fakeProvider{
		global: nothing,
		in: func(src domain.Source, _ string) ([]domain.Track, error) {
			if src.Kind == domain.SourceSaved {
				return nil, boom
			}
			return []domain.Track{track("d9", "Песня", "Кто-то", 3*time.Minute, src)}, nil
		},
	}
	got, err := New(p, nil).Search(context.Background(), "песня", []domain.Source{saved, user}, func([]domain.Track) {})
	if err != nil || len(got) != 1 {
		t.Fatalf("ошибка одного источника не должна ронять поиск: %v, %d", err, len(got))
	}

	failing := &fakeProvider{
		global:    nothing,
		globalErr: boom,
		in:        func(domain.Source, string) ([]domain.Track, error) { return nil, boom },
	}
	_, err = New(failing, nil).Search(context.Background(), "песня", []domain.Source{user}, func([]domain.Track) {})
	if !errors.Is(err, boom) {
		t.Errorf("если не ответил никто — возвращается ошибка, получили %v", err)
	}
}

func keys(ts []domain.Track) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

// TestSimilar: похожие — сначала тот же исполнитель, затем канал и случайное
// по индексу; сид и отведённые не попадаются.
func TestSimilar(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	tracks := []domain.Track{
		{ID: "seed", Title: "Пачка сигарет", Artist: "Кино", Duration: 4 * time.Minute},
		{ID: "a1", Title: "Группа крови", Artist: "Кино", Duration: 4 * time.Minute},
		{ID: "a2", Title: "Звезда по имени Солнце", Artist: "Кино", Duration: 4 * time.Minute},
		{ID: "b1", Title: "Никогда", Artist: "Пикник", Duration: 4 * time.Minute},
		{ID: "c1", Title: "Пачка сигарет (кавер)", Artist: "Другие", Duration: 4 * time.Minute},
	}
	for i := range tracks {
		tracks[i].Source = channel
	}
	x.mu.Lock()
	x.shelves[channel.Key()] = &shelf{Source: channel, Tracks: tracks}
	x.order = append(x.order, channel.Key())
	x.mu.Unlock()

	svc := New(nil, x)
	seed := tracks[0]
	got := svc.Similar(seed, func(string) bool { return false }, 10)
	ids := keys(got)
	if slices.Contains(ids, "seed") {
		t.Errorf("сид не должен попадать в похожие: %v", ids)
	}
	if !slices.Contains(ids, "a1") || !slices.Contains(ids, "a2") {
		t.Errorf("треки исполнителя должны быть в похожих: %v", ids)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Errorf("дубль %s: %v", id, ids)
		}
		seen[id] = true
	}
	// Отведённые из очереди не приходят.
	got2 := svc.Similar(seed, func(id string) bool { return id == "a1" }, 10)
	if slices.Contains(keys(got2), "a1") {
		t.Errorf("отведённый a1 вернулся: %v", keys(got2))
	}
}
