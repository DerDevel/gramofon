package search

import (
	"context"
	"errors"
	"log"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gramofon/internal/domain"
	"gramofon/internal/jsonfile"
	"gramofon/internal/query"
)

// Индекс музыки — основа поиска «по всему Telegram». Сервер не ищет треки по
// названию и исполнителю (см. tgapi.SearchIn), поэтому музыка источников
// выкачивается постранично в фоне и хранится на диске, а запрос сопоставляется
// с индексом мгновенно. Запросы к серверу идут по одному и не чаще раза в
// pagePause: иначе Telegram отвечает FLOOD_WAIT.
const (
	pageSize     = 100              // столько музыки сервер отдаёт за запрос
	maxShelf     = 2000             // сколько треков хранить на один источник
	refreshEvery = 10 * time.Minute // как часто проверять источник на новые посты
	refreshPages = 5                // страниц за одну такую проверку
	pagePause    = 150 * time.Millisecond
	notifyEvery  = time.Second // как часто напоминать интерфейсу об изменениях
	flushEvery   = 5 * time.Second
	maxLocal     = 200 // сколько совпадений из индекса показывать
)

// shelf — музыка одного источника, от новых постов к старым. Полку целиком
// подменяет выкачка; читатели видят либо старую, либо новую.
type shelf struct {
	Source domain.Source  `json:"source"`
	Tracks []domain.Track `json:"tracks"`
	Next   int            `json:"next"` // откуда продолжать выкачку; 0 — выкачано всё
	Top    int            `json:"top"`  // новейший пост на момент выкачки
	At     time.Time      `json:"at"`   // когда источник обновляли

	Fails  int         `json:"-"` // неудач подряд — от них растёт пауза перед повтором
	FailAt time.Time   `json:"-"`
	Text   []trackText `json:"-"` // поисковые строки треков; nil — рассчитываются на месте
}

// Index — локальный индекс музыки. Чтение — из любого потока; меняет индекс
// только фоновая выкачка Run.
type Index struct {
	provider Provider
	dir      string

	mu        sync.RWMutex
	shelves   map[string]*shelf
	order     []string
	rev       int
	stop      context.CancelFunc
	done      chan struct{} // закрывается, когда Run вернулся
	dirty     map[string]bool
	turn      int      // на ком остановилась достройка — она идёт по кругу
	savedKeys []string // порядок источников, каким он записан в каталоге
	listeners []func()
	lastFlush time.Time
	pingAt    time.Time
	pingTimer *time.Timer

	wake chan struct{}
	pace paceMaker
}

// NewIndex создаёт индекс; dir — каталог файлов. Прежде выкачанное читает Load.
func NewIndex(p Provider, dir string) *Index {
	return &Index{
		provider: p, dir: dir,
		shelves: map[string]*shelf{}, dirty: map[string]bool{},
		wake: make(chan struct{}, 1),
	}
}

// Load читает сохранённый индекс: порядок источников задаёт catalog.json.
func (x *Index) Load() {
	var order []domain.Source
	if err := jsonfile.Read(x.file("catalog.json"), &order); err != nil && !errors.Is(err, jsonfile.ErrNoFile) {
		log.Printf("индекс музыки: каталог не прочитан: %v", err)
	}
	for _, src := range order {
		var s shelf
		if err := jsonfile.Read(x.file(shelfFile(src)), &s); err != nil {
			continue
		}
		s.Source = src
		s.Text = textOf(s.Tracks)
		x.shelves[src.Key()] = &s
		x.order = append(x.order, src.Key())
	}
	x.savedKeys = slices.Clone(x.order) // каталог на диске уже описывает этот порядок
}

// SetSources задаёт источники индекса в порядке важности: новые выкачиваются
// раньше. Не упомянутые источники остаются в индексе.
func (x *Index) SetSources(sources []domain.Source) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, src := range sources {
		key := src.Key()
		if s, ok := x.shelves[key]; ok {
			s.Source = src // доступ к каналу мог обновиться
		} else {
			x.shelves[key] = &shelf{Source: src}
		}
		if !slices.Contains(x.order, key) {
			x.order = append(x.order, key)
		}
	}
	select {
	case x.wake <- struct{}{}:
	default:
	}
}

// Subscribe вызывает fn после каждого изменения индекса; fn работает в своём
// потоке — интерфейсу нужно лишь напомнить о перерисовке.
func (x *Index) Subscribe(fn func()) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.listeners = append(x.listeners, fn)
}

// Rev меняется после каждого обновления индекса.
func (x *Index) Rev() int {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.rev
}

// Shelf возвращает музыку источника — от новых постов к старым. Источника
// может ещё не быть в индексе (первый кадр окна опережает выкачку) — тогда
// пусто.
func (x *Index) Shelf(src domain.Source) []domain.Track {
	x.mu.RLock()
	defer x.mu.RUnlock()
	s := x.shelves[src.Key()]
	if s == nil {
		return nil
	}
	return slices.Clone(s.Tracks)
}

// Sources перечисляет источники индекса в заданном порядке.
func (x *Index) Sources() []domain.Source {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make([]domain.Source, 0, len(x.order))
	for _, key := range x.order {
		out = append(out, x.shelves[key].Source)
	}
	return out
}

// Tracks — все треки индекса без повторов по идентификатору (один и тот же
// файл мог прийти из двух источников). Порядок произвольный.
func (x *Index) Tracks() []domain.Track {
	x.mu.RLock()
	defer x.mu.RUnlock()
	total := 0
	for _, sh := range x.shelves {
		total += len(sh.Tracks)
	}
	seen := make(map[string]struct{}, total)
	out := make([]domain.Track, 0, total)
	for _, sh := range x.shelves {
		for _, tr := range sh.Tracks {
			if _, dup := seen[tr.ID]; dup {
				continue
			}
			seen[tr.ID] = struct{}{}
			out = append(out, tr)
		}
	}
	return out
}

// Count — сколько треков в индексе.
func (x *Index) Count() int {
	x.mu.RLock()
	defer x.mu.RUnlock()
	n := 0
	for _, s := range x.shelves {
		n += len(s.Tracks)
	}
	return n
}

// SearchLocal ищет по индексу название и исполнителя: нужны все слова запроса.
// Результат ранжирован и ограничен maxLocal. И та и другая сторона — в
// обычных буквах (wordsOf, fieldsOf): «lizavet» находит исполнителя
// «ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ».
func (x *Index) SearchLocal(q string) []domain.Track {
	tokens := wordsOf(q)
	if len(tokens) == 0 {
		return nil
	}
	x.mu.RLock()
	var found []domain.Track
	for _, key := range x.order {
		s := x.shelves[key]
		for i, t := range s.Tracks {
			text := s.text(i)
			if query.MatchLower(tokens, text.fields[:]) > 0 {
				found = append(found, t)
			}
		}
	}
	x.mu.RUnlock()
	if len(found) > maxLocal*4 { // ранжировать всё дорого: оставляем лучшее по дате
		slices.SortStableFunc(found, func(a, b domain.Track) int { return b.Date.Compare(a.Date) })
		found = found[:maxLocal*4]
	}
	return limit(Rank(tokens, slices.Values(found)), maxLocal)
}

// Latest — новейшие треки индекса.
func (x *Index) Latest(n int) []domain.Track {
	x.mu.RLock()
	// Полки идут от новых постов к старым, поэтому новейшие n треков лежат
	// в первых n каждой полки — весь индекс копировать не нужно.
	var out []domain.Track
	for _, key := range x.order {
		out = append(out, limit(x.shelves[key].Tracks, n)...)
	}
	x.mu.RUnlock()
	slices.SortStableFunc(out, func(a, b domain.Track) int { return b.Date.Compare(a.Date) })
	return limit(out, n)
}

// LatestAll — вся коллекция индекса от новых к старым: «Играть всё» на полке
// «Новинки» ставит в очередь её целиком (на карточках показаны первые 20),
// а не только видимые полки.
func (x *Index) LatestAll() []domain.Track {
	x.mu.RLock()
	var out []domain.Track
	for _, key := range x.order {
		out = append(out, x.shelves[key].Tracks...)
	}
	x.mu.RUnlock()
	slices.SortStableFunc(out, func(a, b domain.Track) int { return b.Date.Compare(a.Date) })
	return out
}

// Fetching — есть ли источник с недокачанными страницами: библиотека
// пополняется прямо сейчас, и об этом можно показывать индикатор. Проверка
// «пришло ли что-то новое» без добавления страниц индикатор не зажигает.
func (x *Index) Fetching() bool {
	x.mu.RLock()
	defer x.mu.RUnlock()
	for _, s := range x.shelves {
		if s.Next != 0 {
			return true
		}
	}
	return false
}

// More сообщает, ждёт ли источник продолжения выкачки: в нём ещё есть музыка,
// которую индекс не успел принести.
func (x *Index) More(src domain.Source) bool {
	x.mu.RLock()
	defer x.mu.RUnlock()
	s := x.shelves[src.Key()]
	return s != nil && s.Next != 0
}

// SourceStat — источник индекса и сколько его музыки уже выкачано.
type SourceStat struct {
	Source domain.Source
	Count  int
}

// Stats перечисляет источники индекса с числом треков — одним обходом полок,
// не копируя саму музыку.
func (x *Index) Stats() []SourceStat {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make([]SourceStat, 0, len(x.order))
	for _, key := range x.order {
		if s := x.shelves[key]; s != nil {
			out = append(out, SourceStat{Source: s.Source, Count: len(s.Tracks)})
		}
	}
	return out
}

// Artist — исполнитель, сколько его треков в индексе и один из них — для
// обложки карточки.
type Artist struct {
	Name  string
	Count int
	Track domain.Track
}

// Artists подводит исполнителей индекса по числу треков — наверху самые
// частые. Дуэт считается обоим исполнителям, а подпись канала исполнителем
// не считается (см. channelStamp).
func (x *Index) Artists(n int) []Artist {
	type tally struct {
		count int
		track domain.Track
		where map[string]int // в каких каналах и сколько — чтобы узнать подпись канала
	}
	x.mu.RLock()
	counts := map[string]*tally{}
	totals := map[string]int{}    // сколько треков каждого канала подписаны хоть кем-то
	titles := map[string]string{} // и как эти каналы называются
	for _, key := range x.order {
		for _, t := range x.shelves[key].Tracks {
			names := performers(t)
			channelKey := ""
			if t.Source.Kind == domain.SourceChannel && len(names) > 0 {
				channelKey = t.Source.Key()
				totals[channelKey]++
				titles[channelKey] = t.Source.Title
			}
			for _, name := range names {
				c := counts[name]
				if c == nil {
					c = &tally{track: t}
					counts[name] = c
				}
				c.count++
				if channelKey != "" {
					if c.where == nil {
						c.where = map[string]int{}
					}
					c.where[channelKey]++
				}
			}
		}
	}
	x.mu.RUnlock()
	out := make([]Artist, 0, len(counts))
	for name, c := range counts {
		if channelStamp(name, c.where, titles, totals, c.count) {
			continue
		}
		out = append(out, Artist{Name: name, Count: c.count, Track: c.track})
	}
	slices.SortFunc(out, func(a, b Artist) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out[:min(n, len(out))]
}

// Доли, при которых имя в поле исполнителя признаётся подписью канала.
const (
	brandShare = 0.5  // имя стоит на половине треков канала — и совпадает с его названием
	nameShare  = 0.25 // на четверти — и в нём слово подборки
	brandMin   = 100  // треков в канале: на короткой выборке доля ничего не доказывает
)

// notNames — то, что стоит в поле исполнителя вместо имени: ссылки и
// приглашения канала, заглушки файлов. Сопоставляются по началу слова.
var notNames = []string{
	"t.me", "telegram", "tg:", "@", "http", "vk.com", "vk/", "youtu", "instagram", "dzen", "подпис",
	"unknown", "неизвестн", "various artist", "no artist",
}

// genericWords — слова подборки: «Лизавет Music» — название канала, а не музыкант.
var genericWords = []string{
	"музык", "музик", "мусик", "мьюзик", "music", "muzik", "musik", "песн", "song", "трек", "track",
	"хит", "hit", "плейлист", "playlist", "новинк", "чарт",
}

// channelStamp сообщает, что имя — подпись канала, а не исполнитель. Ссылка
// или заглушка не бывают именем при любой частоте. Остальное различается
// долей: имя, совпадающее с названием канала, подписывает половину его
// треков («Музыка в машину» в канале «АВТО | Музыка в машину»), слово
// подборки — четверть. Музыканта это не задевает: на четверть канала он
// набирается и у фан-клуба, но его имя не совпадает с названием целиком
// и не зовётся «music». where — в каких каналах и сколько стоит имя,
// totals — сколько треков каждого канала подписаны хоть кем-то, titles —
// как каналы называются, count — сколько треков с этим именем всего.
// notNameMatcher, genericMatcher — matcher по спискам выше; строится один раз.
var (
	notNameMatcher = newMatcher([][]string{notNames})
	genericMatcher = newMatcher([][]string{genericWords})
)

func channelStamp(name string, where map[string]int, titles map[string]string, totals map[string]int, count int) bool {
	plain := trackText{combined: plainName(name)}
	if plain.hit(notNameMatcher) != 0 {
		return true
	}
	for key, inChannel := range where {
		total := totals[key]
		if total < brandMin || float64(inChannel) < brandShare*float64(count) {
			continue // в этом канале меньше половины всех треков с таким именем
		}
		share := float64(inChannel) / float64(total)
		if share >= brandShare && namesChannel(plain.combined, titles[key]) {
			return true
		}
		if share >= nameShare && plain.hit(genericMatcher) != 0 {
			return true
		}
	}
	return false
}

// namesChannel — имя совпадает с названием канала или с одним из его
// разделов: «АВТО | Музыка в машину» подписывает треки «Музыка в машину».
// Оба — уже в обычных буквах (plainName).
func namesChannel(plain, title string) bool {
	if plain == "" {
		return false
	}
	parts := strings.FieldsFunc(plainName(title), func(r rune) bool { return strings.ContainsRune("|,/·•~—–", r) })
	return slices.ContainsFunc(parts, func(p string) bool { return strings.TrimSpace(p) == plain })
}

// Капительные и миниатюрные буквы — настоящие латинские («ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ» —
// lizavet music), но русские названия пишут ими как похожими русскими буквами
// («Муɜыᴋᴀ ʙ ʍᴀɯину»). Поэтому две таблицы: рядом с кириллицей буква читается
// как русская, в латинском тексте — как латинская.
var (
	latinLetters = map[rune]rune{
		'\u1D00': 'a', '\u0299': 'b', '\u1D04': 'c', '\u1D05': 'd', '\u1D07': 'e', '\uA730': 'f',
		'\u0262': 'g', '\u029C': 'h', '\u026A': 'i', '\u1D0A': 'j', '\u1D0B': 'k', '\u029F': 'l',
		'\u1D0D': 'm', '\u0274': 'n', '\u1D0F': 'o', '\u1D18': 'p', '\u0280': 'r', '\uA731': 's',
		'\u1D1B': 't', '\u1D1C': 'u', '\u1D20': 'v', '\u1D21': 'w', '\u028F': 'y', '\u1D22': 'z',
		'\u025C': 'e', '\u0261': 'g', '\u0266': 'h', '\u02B0': 'h', '\u028B': 'v', '\u0270': 'm', '\u028D': 'w', '\u026F': 'm',
	}
	cyrillicLetters = map[rune]rune{
		'\u1D00': 'а', '\u0299': 'в', '\u1D04': 'с', '\u1D05': 'д', '\u1D07': 'е', '\uA730': 'ф',
		'\u0262': 'г', '\u029C': 'х', '\u026A': 'и', '\u1D0A': 'й', '\u1D0B': 'к', '\u029F': 'л',
		'\u1D0D': 'м', '\u0274': 'н', '\u1D0F': 'о', '\u1D18': 'р', '\u0280': 'р', '\uA731': 'с',
		'\u1D1B': 'т', '\u1D1C': 'у', '\u1D20': 'в', '\u1D21': 'ш', '\u028F': 'у', '\u1D22': 'з',
		'\u025C': 'з', '\u0261': 'г', '\u0266': 'х', '\u02B0': 'х', '\u028B': 'в', '\u0270': 'м', '\u028D': 'м', '\u026F': 'ш',
	}
)

// plainName — текст в нижнем регистре обычными буквами: по нему ищутся слова
// и сравниваются названия, какие бы буквы ни употребил канал.
func plainName(s string) string {
	s = strings.ToLower(s)
	table := latinLetters
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) {
		table = cyrillicLetters
	}
	return strings.Map(func(r rune) rune {
		if l, ok := table[r]; ok {
			return l
		}
		return r
	}, s)
}

// ByArtist — треки исполнителя, в точности по имени.
func (x *Index) ByArtist(name string) []domain.Track {
	return x.filter(func(t domain.Track, _ trackText) bool { return slices.Contains(performers(t), name) })
}

// Any — треки, у которых хоть одно из слов начинает слово в названии,
// исполнителе или источнике: так собираются подборки по настроению. По началу
// слова, а не по вхождению: «сна» находит «для сна» и «сначала», но не «весну».
func (x *Index) Any(words ...string) []domain.Track {
	m := newMatcher([][]string{words})
	return x.filter(func(_ domain.Track, text trackText) bool { return text.hit(m) != 0 })
}

// Random — n случайных треков индекса; skip отводит чужие. Порядок
// перемешан: так звучит «радио».
func (x *Index) Random(n int, skip func(id string) bool) []domain.Track {
	all := x.filter(func(t domain.Track, _ trackText) bool { return !skip(t.ID) })
	rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	return limit(all, n)
}

// Counts — для каждой группы слов столько треков, сколько нашёл бы Any. Группы
// обходят индекс вместе — одним проходом по каждому треку: главной нужны
// только числа по всем настроениям сразу, и делается это на каждом изменении
// индекса.
func (x *Index) Counts(groups [][]string) []int {
	counts := make([]int, len(groups))
	m := newMatcher(groups)
	x.mu.RLock()
	defer x.mu.RUnlock()
	for _, key := range x.order {
		s := x.shelves[key]
		for i := range s.Tracks {
			for mask := s.text(i).hit(m); mask != 0; mask &= mask - 1 {
				counts[bits.TrailingZeros64(mask)]++
			}
		}
	}
	return counts
}

// trackText — поисковые строки трека: название и исполнитель в обычных буквах
// и всё, по чему его узнают подборки, — название, исполнитель и источник.
// Рассчитываются один раз, когда музыка попадает в индекс: на десятках тысяч
// треков приводить их заново на каждый поиск и каждую сводку главной —
// заметные десятки миллисекунд.
type trackText struct {
	fields   [2]string // для поиска: wordsOf / fieldsOf
	combined string    // для подборок
}

// textOf — поисковые строки всех треков полки.
func textOf(tracks []domain.Track) []trackText {
	out := make([]trackText, len(tracks))
	for i := range tracks {
		out[i] = trackTextOf(tracks[i])
	}
	return out
}

// trackTextOf — поисковые строки трека.
func trackTextOf(t domain.Track) trackText {
	title, artist := plainName(t.DisplayTitle()), plainName(t.DisplayArtist())
	return trackText{fields: [2]string{title, artist}, combined: title + " " + artist + " " + plainName(t.Source.Title)}
}

// text — поисковые строки i-го трека полки: готовые, а если полка собрана
// без них, — рассчитанные на месте.
func (s *shelf) text(i int) trackText {
	if i < len(s.Text) {
		return s.Text[i]
	}
	return trackTextOf(s.Tracks[i])
}

// matcher — слова подборок, разложенные по первой букве. Слово трека
// сверяется только с теми словами подборок, что начинаются той же буквой:
// настроений четырнадцать, у каждого около десяти слов, и сравнивать каждое
// слово трека со всеми сотней — значит обходить индекс в несколько раз дольше.
type matcher struct {
	byFirst map[rune][]prefix
	all     uint64 // биты всех групп — найдя каждую, обход текста останавливается
}

type prefix struct {
	group int
	text  string
}

// newMatcher собирает matcher из групп слов; группа — одна подборка. Групп
// должно быть не больше 64: результат — битовая маска, лишние группы не считаются.
func newMatcher(groups [][]string) *matcher {
	m := &matcher{byFirst: map[rune][]prefix{}}
	for g, words := range groups {
		if g < 64 {
			m.all |= 1 << g
		}
		for _, w := range words {
			if w = strings.ToLower(w); w != "" {
				first, _ := utf8.DecodeRuneInString(w)
				m.byFirst[first] = append(m.byFirst[first], prefix{group: g, text: w})
			}
		}
	}
	return m
}

// hit — каким группам соответствует текст: бит группы ставится, если какое-то
// слово текста начинается с одного из её слов. Текст должен быть уже в
// обычных буквах нижнего регистра (plainName).
func (t trackText) hit(m *matcher) uint64 {
	text, mask := t.combined, uint64(0)
	start := true
	for i, r := range text {
		if start {
			for _, p := range m.byFirst[r] {
				if bit := uint64(1) << p.group; mask&bit == 0 && strings.HasPrefix(text[i:], p.text) {
					if mask |= bit; mask == m.all {
						return mask
					}
				}
			}
		}
		start = opensWord(r)
	}
	return mask
}

// opensWord — после этого знака начинается новое слово: после пробела и
// после знака препинания. Буква и цифра продолжают слово, поэтому «<unknown>»,
// «(Live)» и «rock-archive» находились бы по началу слова «unknown», «live»,
// «archive» — как и после пробела.
func opensWord(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }

// filter обходит весь индекс под одним замком; треки идут в порядке полок.
func (x *Index) filter(keep func(t domain.Track, text trackText) bool) []domain.Track {
	x.mu.RLock()
	defer x.mu.RUnlock()
	var out []domain.Track
	for _, key := range x.order {
		s := x.shelves[key]
		for i, t := range s.Tracks {
			if keep(t, s.text(i)) {
				out = append(out, t)
			}
		}
	}
	return out
}

// ---- Фоновая выкачка ---------------------------------------------------------

// Run выкачивает индекс, пока жив ctx: сперва новые посты во всех источниках,
// затем более старые — по кругу, страница за страницей.
func (x *Index) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	x.mu.Lock()
	x.stop, x.done = cancel, done
	x.mu.Unlock()
	defer close(done)
	x.wakeUp()
	tick := time.NewTicker(refreshEvery / 2)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			x.flush()
			return
		case <-tick.C:
		case <-x.wake:
		}
		for ctx.Err() == nil && x.step(ctx) {
		}
	}
}

// Stop прекращает фоновую выкачку и ждёт, пока она закончит: к этому моменту
// индекс уже сохранён, и его можно читать или стирать, не боясь опозданий.
func (x *Index) Stop() {
	x.mu.Lock()
	stop, timer, done := x.stop, x.pingTimer, x.done
	x.stop, x.pingTimer = nil, nil
	x.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if stop != nil {
		stop()
	}
	if done != nil {
		<-done
	}
}

// Clear опустошает индекс и удаляет сохранённые полки. Индекс хранится, только
// пока выполнен вход: в нём музыка «Избранного» и личных диалогов аккаунта.
func (x *Index) Clear() {
	x.mu.Lock()
	old := x.shelves
	x.shelves, x.order, x.dirty = map[string]*shelf{}, nil, map[string]bool{}
	x.mu.Unlock()
	for _, s := range old {
		if err := os.Remove(x.file(shelfFile(s.Source))); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("индекс музыки: не удалена полка %s: %v", s.Source.Title, err)
		}
	}
	if err := os.Remove(x.file("catalog.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("индекс музыки: не удалён каталог: %v", err)
	}
	x.ping()
}

// Drop убирает источник из индекса вместе с сохранённой полкой.
func (x *Index) Drop(src domain.Source) {
	x.mu.Lock()
	key := src.Key()
	if _, ok := x.shelves[key]; ok {
		delete(x.shelves, key)
		x.order = slices.DeleteFunc(x.order, func(k string) bool { return k == key })
		delete(x.dirty, key)
		x.rev++
	}
	x.mu.Unlock()
	if err := os.Remove(x.file(shelfFile(src))); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("индекс музыки: не удалена полка %s: %v", src.Title, err)
	}
	x.ping()
}

// step делает одну единицу работы и сообщает, была ли она.
func (x *Index) step(ctx context.Context) bool {
	// Сохранение — прежде работы, а не после: выкачка занимает минуты, и всё
	// это время индекс не должен жить только в памяти.
	if time.Since(x.lastFlush) > flushEvery {
		x.flush()
	}
	if keys := x.pending("refresh"); len(keys) > 0 {
		x.update(ctx, keys[0], x.refresh)
		return true
	}
	if keys := x.pending("deepen"); len(keys) > 0 {
		x.update(ctx, keys[0], x.deepen)
		x.mu.Lock()
		x.turn++
		x.mu.Unlock()
		return true
	}
	return false
}

// pending перечисляет источники, которым нужна работа kind и которые не
// ждут окончания паузы после ошибки. Достройка идёт по кругу: очередь
// начинается с источника, которому она доставалась последним, — иначе первый
// по порядку выкачивался бы до предела, пока остальные ждут.
func (x *Index) pending(kind string) []string {
	x.mu.RLock()
	defer x.mu.RUnlock()
	var keys []string
	start := 0
	if kind == "deepen" && len(x.order) > 0 {
		start = x.turn % len(x.order)
	}
	for i := range x.order {
		key := x.order[(start+i)%len(x.order)]
		s := x.shelves[key]
		if time.Since(s.FailAt) < backoff(s.Fails) {
			continue
		}
		switch kind {
		case "refresh":
			if s.At.IsZero() || time.Since(s.At) >= refreshEvery {
				keys = append(keys, key)
			}
		case "deepen":
			if s.Next != 0 && len(s.Tracks) < maxShelf {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

func backoff(fails int) time.Duration {
	if fails == 0 {
		return 0
	}
	return min(5*time.Second<<(fails-1), 2*time.Minute)
}

// update выполняет работу над копией полки — сетевые запросы идут без замка —
// и подменяет полку целиком. Неудача тоже запоминается в полке: пауза перед
// повтором растёт, и неисправный источник не крутится бесконечно.
func (x *Index) update(ctx context.Context, key string, job func(context.Context, *shelf) (bool, error)) {
	x.mu.RLock()
	current, ok := x.shelves[key]
	if !ok {
		x.mu.RUnlock() // источник убрали из индекса между выбором работы и запросом
		return
	}
	work := *current
	x.mu.RUnlock()
	changed, err := job(ctx, &work)
	if err == nil && changed {
		work.Text = textOf(work.Tracks) // вне замка: поисковые строки для новой страницы
	}
	x.mu.Lock()
	if _, ok := x.shelves[key]; !ok {
		x.mu.Unlock() // источник убрали из индекса, пока шёл запрос
		return
	}
	if err != nil {
		work.Fails++
		work.FailAt = time.Now()
	} else {
		work.Fails, work.FailAt = 0, time.Time{}
		x.dirty[key] = true
		if changed {
			x.rev++
		}
	}
	x.shelves[key] = &work
	x.mu.Unlock()
	x.ping()
}

// refresh приносит новые посты источника: страницы идут от самых новых, пока
// не встретится уже известный пост. Первый раз источник получает до
// refreshPages страниц — они становятся началом полки, а точка продолжения
// запоминается для deepen.
func (x *Index) refresh(ctx context.Context, s *shelf) (bool, error) {
	known, offset, fresh, next := s.Top, 0, 0, 0
	for page := 0; page < refreshPages; page++ {
		tracks, more, err := x.page(ctx, s.Source, offset)
		if err != nil {
			return fresh > 0, err
		}
		before := len(s.Tracks)
		if known == 0 {
			// Новый источник: страницы приходят от новых к старым — в конец полки.
			s.Tracks = appendUnique(s.Tracks, tracks)
		} else {
			// Посты, которых не было при прошлой проверке, — новее всей полки.
			var added []domain.Track
			for _, t := range tracks {
				if t.MessageID > known {
					added = append(added, t)
				}
			}
			s.Tracks = prependUnique(added, s.Tracks)
		}
		fresh += len(s.Tracks) - before
		s.Top = max(s.Top, newestMessage(tracks))
		next = more
		reached := known > 0 && len(tracks) > 0 && tracks[len(tracks)-1].MessageID <= known
		if next == 0 || reached {
			break
		}
		offset = next
	}
	if known == 0 {
		s.Next = next // 0 — музыка в источнике кончилась; иначе выкачка продолжится отсюда
	}
	s.At = time.Now()
	return fresh > 0 || known == 0, nil
}

// deepen достраивает полку более старой музыкой — одной страницей.
func (x *Index) deepen(ctx context.Context, s *shelf) (bool, error) {
	if s.Next == 0 {
		return false, nil // музыка в источнике кончилась — запрос не нужен
	}
	tracks, next, err := x.page(ctx, s.Source, s.Next)
	if err != nil {
		return false, err
	}
	s.Tracks = appendUnique(s.Tracks, tracks)
	s.Next = next
	s.At = time.Now()
	return len(tracks) > 0, nil
}

// page запрашивает страницу у источника, выждав очередь; после FLOOD_WAIT
// очередь стоит столько, сколько просил сервер.
func (x *Index) page(ctx context.Context, src domain.Source, offset int) ([]domain.Track, int, error) {
	if err := x.pace.wait(ctx); err != nil {
		return nil, 0, err
	}
	tracks, next, err := x.provider.MusicPage(ctx, src, offset, pageSize)
	x.pace.spent()
	var flood interface{ RetryAfter() time.Duration }
	if errors.As(err, &flood) {
		x.pace.penalty(flood.RetryAfter())
	}
	return tracks, next, err
}

// flush сохраняет изменившиеся полки; порядок источников — вместе с ними и
// когда список источников менялся. Без изменений файлы не перезаписываются.
func (x *Index) flush() {
	type file struct {
		name string
		data *shelf
	}
	x.mu.Lock()
	x.lastFlush = time.Now()
	files := make([]file, 0, len(x.dirty))
	for key := range x.dirty {
		if s := x.shelves[key]; s != nil {
			files = append(files, file{shelfFile(s.Source), s})
		}
	}
	x.dirty = map[string]bool{}
	var order []domain.Source
	if len(files) > 0 || !slices.Equal(x.order, x.savedKeys) {
		for _, key := range x.order {
			order = append(order, x.shelves[key].Source)
		}
		x.savedKeys = slices.Clone(x.order)
	}
	x.mu.Unlock()
	for _, f := range files {
		if err := jsonfile.Write(x.file(f.name), f.data, 0o600); err != nil {
			log.Printf("индекс музыки: не сохранён %s: %v", f.name, err)
		}
	}
	if order != nil {
		if err := jsonfile.Write(x.file("catalog.json"), order, 0o600); err != nil {
			log.Printf("индекс музыки: не сохранён каталог: %v", err)
		}
	}
}

// ping уведомляет подписчиков не чаще notifyEvery; уведомление, пришедшее
// слишком рано, не теряется — оно уходит следующей порцией.
func (x *Index) ping() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if time.Since(x.pingAt) < notifyEvery {
		if x.pingTimer == nil {
			x.pingTimer = time.AfterFunc(notifyEvery, func() {
				x.mu.Lock()
				x.pingTimer = nil
				x.mu.Unlock()
				x.ping()
			})
		}
		return
	}
	x.pingAt = time.Now()
	for _, fn := range slices.Clone(x.listeners) {
		go fn()
	}
}

func (x *Index) wakeUp() {
	select {
	case x.wake <- struct{}{}:
	default:
	}
}

func (x *Index) file(name string) string { return filepath.Join(x.dir, name) }

func shelfFile(src domain.Source) string {
	return "shelf-" + strings.ReplaceAll(src.Key(), ":", "_") + ".json"
}

// paceMaker — очередь запросов: не чаще pagePause, а после FLOOD_WAIT —
// ровно столько, сколько просил сервер.
type paceMaker struct {
	mu   sync.Mutex
	next time.Time
}

func (p *paceMaker) wait(ctx context.Context) error {
	p.mu.Lock()
	d := time.Until(p.next)
	p.mu.Unlock()
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (p *paceMaker) spent() { p.hold(pagePause) }

func (p *paceMaker) penalty(d time.Duration) { p.hold(d) }

func (p *paceMaker) hold(d time.Duration) {
	p.mu.Lock()
	if until := time.Now().Add(d); until.After(p.next) {
		p.next = until
	}
	p.mu.Unlock()
}

// prependUnique ставит fresh перед known — от новых к старым — без повторов.
func prependUnique(fresh, known []domain.Track) []domain.Track {
	seen := make(map[string]bool, len(known)+len(fresh))
	for _, t := range known {
		seen[t.ID] = true
	}
	out := make([]domain.Track, 0, len(known)+len(fresh))
	for _, t := range fresh {
		if !seen[t.ID] {
			seen[t.ID] = true
			out = append(out, t)
		}
	}
	return append(out, known...)
}

// appendUnique добавляет older в конец без повторов.
func appendUnique(known, older []domain.Track) []domain.Track {
	seen := make(map[string]bool, len(known)+len(older))
	for _, t := range known {
		seen[t.ID] = true
	}
	out := slices.Clone(known)
	for _, t := range older {
		if !seen[t.ID] {
			seen[t.ID] = true
			out = append(out, t)
		}
	}
	return out
}

// newestMessage — идентификатор самого нового сообщения страницы.
func newestMessage(tracks []domain.Track) int {
	top := 0
	for _, t := range tracks {
		top = max(top, t.MessageID)
	}
	return top
}

func limit(tracks []domain.Track, n int) []domain.Track { return tracks[:min(len(tracks), n)] }

// performers — имена исполнителей трека. Если исполнитель не задан, имя ищется
// в начале названия («Исполнитель — Песня»). Название источника, которым
// DisplayArtist подменяет пустого исполнителя, исполнителем не считается.
func performers(t domain.Track) []string {
	name := t.Artist
	if name == "" {
		for _, sep := range []string{" - ", " – ", " — "} {
			if before, _, ok := strings.Cut(t.Title, sep); ok {
				name = before
				break
			}
		}
	}
	return artistNames(name)
}

// artistNames разбивает строку исполнителей на имена: «A, B & C» → A, B, C.
func artistNames(artist string) []string {
	parts := strings.FieldsFunc(artist, func(r rune) bool { return r == ',' || r == ';' || r == '&' })
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
