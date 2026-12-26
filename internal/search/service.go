// Package search — поиск музыки «по всему Telegram». Основу составляет
// локальный индекс: сервер не ищет треки по названию и исполнителю, поэтому
// музыка источников выкачивается заранее (см. Index), а запрос мгновенно
// сопоставляется с индексом. Ответы сервера — глобальный поиск по подпискам и
// поиск по тексту постов — идут параллельно и добавляются к результату без
// повторов. Чем раньше пришли данные, тем раньше их видит пользователь:
// onPartial вызывается после каждого ответа.
package search

import (
	"cmp"
	"context"
	"iter"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"gramofon/internal/domain"
	"gramofon/internal/query"
)

// Provider — то, что умеет искать и выкачивать музыку (шлюз Telegram или демо).
type Provider interface {
	SearchGlobal(ctx context.Context, query string, limit int) ([]domain.Track, error)
	SearchIn(ctx context.Context, src domain.Source, query string, limit int) ([]domain.Track, error)
	MusicPage(ctx context.Context, src domain.Source, offsetID, limit int) ([]domain.Track, int, error)
}

type Service struct {
	provider Provider
	index    *Index
	// Одновременных запросов немного: Telegram отвечает flood wait тому,
	// кто ищет сразу в сотне диалогов.
	parallel int
}

// New создаёт службу поиска с индексом: индекс отвечает мгновенно, сервер
// добавляет то, что нашёл сам.
func New(p Provider, index *Index) *Service {
	return &Service{provider: p, index: index, parallel: 4}
}

// Index — индекс музыки, которым пользуется служба.
func (s *Service) Index() *Index { return s.index }

// Search ищет по индексу, в глобальном поиске и по тексту постов всех
// источников. Ошибку возвращает, только если не ответил ни один серверный
// источник. onPartial вызывается последовательно после каждого ответа —
// с текущим ранжированным слиянием.
func (s *Service) Search(ctx context.Context, q string, sources []domain.Source, onPartial func([]domain.Track)) ([]domain.Track, error) {
	tokens := wordsOf(q)
	var (
		mu       sync.Mutex
		merged   = map[string]domain.Track{}
		failed   int
		firstErr error
	)
	// report принимает результат одного источника и отдаёт подписанту слияние.
	// Замок держится и во время вызова: onPartial всегда вызывается по одному.
	report := func(tracks []domain.Track, err error) {
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			failed++
			firstErr = errorsOr(firstErr, err)
			return
		}
		for _, t := range tracks {
			merge(merged, t)
		}
		onPartial(Rank(tokens, maps.Values(merged)))
	}

	// Индекс не ходит в сеть: его результат виден сразу.
	if s.index != nil {
		report(s.index.SearchLocal(q), nil)
	}

	sem := make(chan struct{}, s.parallel)
	var wg sync.WaitGroup
	wg.Add(1 + len(sources))
	go func() {
		defer wg.Done()
		sem <- struct{}{}
		defer func() { <-sem }()
		tracks, err := s.provider.SearchGlobal(ctx, q, 100)
		report(tracks, err)
	}()
	for _, src := range sources {
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			tracks, err := s.provider.SearchIn(ctx, src, q, 50)
			report(tracks, err)
		}()
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if failed == 1+len(sources) {
		return nil, firstErr
	}
	return Rank(tokens, maps.Values(merged)), nil
}

// Refresh пересобирает готовый результат поиска prev: индекс мог подрасти с
// момента поиска, и по запросу q в нём появились новые треки.
func (s *Service) Refresh(q string, prev []domain.Track) []domain.Track {
	merged := make(map[string]domain.Track, len(prev))
	for _, t := range prev {
		merge(merged, t)
	}
	if s.index != nil {
		for _, t := range s.index.SearchLocal(q) {
			merge(merged, t)
		}
	}
	return Rank(wordsOf(q), maps.Values(merged))
}

func errorsOr(err, next error) error {
	if err == nil {
		return next
	}
	return err
}

// merge оставляет один трек с данным id — тот, что найден в более надёжном месте.
func merge(merged map[string]domain.Track, t domain.Track) {
	if old, ok := merged[t.ID]; !ok || sourceRank(t.Source) > sourceRank(old.Source) {
		merged[t.ID] = t
	}
}

// sourceRank — насколько источнику можно доверять как месту, где лежит трек.
func sourceRank(s domain.Source) int {
	switch s.Kind {
	case domain.SourceSaved:
		return 3
	case domain.SourceChannel:
		return 2
	case domain.SourceUser, domain.SourceChat:
		return 1
	}
	return 0
}

// Rank сортирует треки, соответствующие всем словам запроса:
// точнее совпадение → надёжнее источник → длиннее трек → свежее.
func Rank(tokens []string, tracks iter.Seq[domain.Track]) []domain.Track {
	out := make([]domain.Track, 0, 32)
	for t := range tracks {
		if matches(tokens, t) {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Track) int {
		return cmp.Or(
			score(tokens, b)-score(tokens, a),
			sourceRank(b.Source)-sourceRank(a.Source),
			cmp.Compare(int64(b.Duration), int64(a.Duration)),
			b.Date.Compare(a.Date),
		)
	})
	return out
}

// wordsOf — слова запроса, fieldsOf — название и исполнитель трека; и те и
// другие в обычных буквах (plainName), чтобы «lizavet» находил исполнителя
// «ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ». Сопоставляются всегда только через эти две функции.
func wordsOf(q string) []string { return query.Tokens(plainName(q)) }

func fieldsOf(t domain.Track) []string {
	return []string{plainName(t.DisplayTitle()), plainName(t.DisplayArtist())}
}

// matches: пустой запрос пропускает всё, иначе нужны все слова запроса.
// Поля уже в нижнем регистре (fieldsOf) — поэтому MatchLower.
func matches(tokens []string, t domain.Track) bool {
	return len(tokens) == 0 || query.MatchLower(tokens, fieldsOf(t)) > 0
}

// score — насколько трек соответствует запросу; положителен для всего, что прошло matches.
func score(tokens []string, t domain.Track) int {
	s := max(query.MatchLower(tokens, fieldsOf(t)), 0)
	switch d := t.Duration; {
	case time.Minute <= d && d <= 45*time.Minute:
		s += 6 // похоже на полноценную песню
	case d < 30*time.Second:
		s -= 6 // фрагмент или обрывок
	}
	if t.Lossless {
		s += 2
	}
	return s
}

// Similar — треки «в том же духе», для радио: тот же исполнитель, затем тот
// же канал, затем случайное по всему индексу. Порядок перемешан; exclude
// отводит то, что уже в очереди. Всё из памяти — безопасно звать из плеера.
func (s *Service) Similar(seed domain.Track, exclude func(string) bool, n int) []domain.Track {
	used := map[string]bool{seed.ID: true}
	skip := func(id string) bool { return used[id] || exclude(id) }
	var out []domain.Track
	add := func(tracks []domain.Track) {
		for _, t := range tracks {
			if skip(t.ID) || len(out) >= n {
				continue
			}
			used[t.ID] = true
			out = append(out, t)
		}
	}
	for _, name := range performers(seed) {
		add(s.index.ByArtist(name))
	}
	add(s.index.Shelf(seed.Source))
	add(s.index.Random(4*n, exclude))
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return limit(out, n)
}
