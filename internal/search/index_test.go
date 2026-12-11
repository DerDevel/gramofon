package search

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gramofon/internal/domain"
)

// pagedProvider — источник музыки: отдаёт треки канала страницами по limit,
// от новых постов к старым, как настоящий Telegram. offsetID — идентификатор
// последнего сообщения предыдущей страницы. Музыка прочих источников — в more.
type pagedProvider struct {
	fakeProvider
	tracks []domain.Track                   // музыка источника channel
	more   map[domain.Source][]domain.Track // музыка остальных источников
	calls  atomic.Int32
	fail   atomic.Bool // отвечать ошибкой

	mu  sync.Mutex
	log []domain.Source // чьи запросы приходили, по порядку
}

func (p *pagedProvider) MusicPage(_ context.Context, src domain.Source, offsetID, limit int) ([]domain.Track, int, error) {
	p.calls.Add(1)
	p.mu.Lock()
	p.log = append(p.log, src)
	p.mu.Unlock()
	if p.fail.Load() {
		return nil, 0, errors.New("сеть недоступна")
	}
	tracks := p.tracks
	if src != channel {
		tracks = p.more[src]
	}
	if len(tracks) == 0 {
		return nil, 0, nil
	}
	start := 0
	if offsetID > 0 {
		start = slices.IndexFunc(tracks, func(t domain.Track) bool { return t.MessageID == offsetID }) + 1
	}
	if start >= len(tracks) {
		return nil, 0, nil
	}
	end := min(start+limit, len(tracks))
	var next int
	if end-start >= limit {
		next = tracks[end-1].MessageID
	}
	return slices.Clone(tracks[start:end]), next, nil
}

// requests — чьи запросы приходили, по порядку.
func (p *pagedProvider) requests() []domain.Source {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.log)
}

// makeTracks — n треков канала: первый — самый новый, идентификаторы постов
// и даты убывают.
func makeTracks(n int) []domain.Track {
	tracks := make([]domain.Track, n)
	for i := range tracks {
		tracks[i] = track(domain.NewTrackID(int64(1000+i)), fmt.Sprintf("Песня %d", i+1), "Квартет Люмир", 3*time.Minute, channel)
		tracks[i].MessageID = 1000 - i
		tracks[i].Date = time.Unix(int64(1_700_000_000+(n-1-i)*60), 0).UTC()
	}
	return tracks
}

func waitFor(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ready(); {
		if time.Now().After(deadline) {
			t.Fatalf("не дождались: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// seed кладёт музыку в индекс напрямую — без сети, для проверок чтения.
func seed(x *Index, src domain.Source, tracks []domain.Track) {
	x.mu.Lock()
	defer x.mu.Unlock()
	key := src.Key()
	x.shelves[key] = &shelf{Source: src, Tracks: tracks}
	if !slices.Contains(x.order, key) {
		x.order = append(x.order, key)
	}
}

// Первый кадр окна опережает выкачку: чтение источника, которого в индексе
// ещё нет, — пусто, а не падение (так падал запуск с настоящим аккаунтом).
func TestMissingSourceIsEmpty(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	if got := x.Shelf(channel); got != nil {
		t.Errorf("Shelf неизвестного источника = %v, want nil", got)
	}
	if x.More(channel) {
		t.Error("More неизвестного источника = true")
	}
	if srcs := x.Sources(); len(srcs) != 0 || x.Count() != 0 {
		t.Errorf("пустой индекс: источников %d, треков %d", len(srcs), x.Count())
	}
	if x.Latest(5) != nil || x.ByArtist("Кто-то") != nil || x.Any("рок") != nil {
		t.Error("пустой индекс должен ничего не находить")
	}
}

// Выкачка идёт страницами до конца музыки, полка — от новых к старым, а после
// перезапуска читается с диска.
func TestIndexDownloadsAndPersists(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(650)} // больше пяти страниц первого прохода
	dir := t.TempDir()
	x := NewIndex(p, dir)
	x.SetSources([]domain.Source{saved, channel})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go x.Run(ctx)
	waitFor(t, "650 треков канала", func() bool { return x.Count() == 650 })

	got := x.Shelf(channel)
	if len(got) != 650 || got[0].MessageID != 1000 || got[649].MessageID != 351 {
		t.Fatalf("полка не «от новых к старым»: %d треков, первый %d, последний %d",
			len(got), got[0].MessageID, got[len(got)-1].MessageID)
	}
	if x.More(channel) {
		t.Error("More = true, хотя музыка в источнике кончилась")
	}
	if x.Count() != 650 {
		t.Errorf("пустой источник («Избранное») не должен попадать в счётчик: %d", x.Count())
	}

	cancel()
	x.Stop() // дожидается сохранения
	again := NewIndex(p, dir)
	again.Load()
	if again.Count() != 650 || len(again.Sources()) != 2 {
		t.Errorf("после перезапуска %d треков и %d источников, ожидалось 650 и 2", again.Count(), len(again.Sources()))
	}
	if ids := again.Latest(3); len(ids) != 3 || ids[0].MessageID != 1000 {
		t.Errorf("Latest после перезапуска: %d треков, первый %d", len(ids), ids[0].MessageID)
	}
}

func TestRefreshAddsOnlyNewPosts(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(150)}
	x := NewIndex(p, t.TempDir())
	s := &shelf{Source: channel}
	if _, err := x.refresh(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if len(s.Tracks) != 150 || s.Next != 0 || s.Top != 1000 {
		t.Fatalf("первая проверка: %d треков, next=%d, top=%d", len(s.Tracks), s.Next, s.Top)
	}

	// Пять новых постов — новые документы с новыми файлами: страницы снова идут
	// сверху и обрываются на известном.
	fresh := makeTracks(5)
	for i := range fresh {
		fresh[i].ID, fresh[i].MessageID = domain.NewTrackID(int64(9000+i)), 1005-i
	}
	p.tracks = append(fresh, p.tracks...)
	got := *s
	if changed, err := x.refresh(context.Background(), &got); err != nil || !changed {
		t.Fatalf("повторная проверка: изменено=%v, ошибка %v", changed, err)
	}
	if len(got.Tracks) != 155 || got.Tracks[0].MessageID != 1005 || got.Tracks[5].MessageID != 1000 {
		t.Fatalf("новые посты должны встать перед прежними: %d треков, первые %d, %d",
			len(got.Tracks), got.Tracks[0].MessageID, got.Tracks[5].MessageID)
	}
	if calls := p.calls.Load(); calls != 3 { // 2 страницы в первый раз, 1 во второй
		t.Errorf("запросов %d, ожидалось 3: страницы после известного поста не нужны", calls)
	}
}

func TestDeepenContinuesFromSavedPoint(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(650)}
	x := NewIndex(p, t.TempDir())
	s := &shelf{Source: channel}
	if _, err := x.refresh(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if len(s.Tracks) != 5*pageSize || s.Next != 1000-5*pageSize+1 {
		t.Fatalf("первый проход: %d треков, next=%d; ожидалось %d и продолжение", len(s.Tracks), s.Next, 5*pageSize)
	}
	// Две страницы достройки; третья уже не нужна — и не должна ходить в сеть.
	calls := p.calls.Load()
	for range 3 {
		if _, err := x.deepen(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.Tracks) != 650 || s.Next != 0 {
		t.Fatalf("после достройки %d треков, next=%d", len(s.Tracks), s.Next)
	}
	if got := p.calls.Load() - calls; got != 2 {
		t.Errorf("запросов при достройке %d, ожидалось 2", got)
	}
	if ids := s.Tracks; ids[500].MessageID != 500 || ids[649].MessageID != 351 {
		t.Errorf("достроенные страницы должны идти в конец: %d, %d", ids[500].MessageID, ids[649].MessageID)
	}
}

// Неудача запоминается в полке: источник не крутится бесконечно, а ждёт паузы.
func TestFailureBacksOff(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(50)}
	x := NewIndex(p, t.TempDir())
	x.SetSources([]domain.Source{channel})
	p.fail.Store(true)
	x.update(context.Background(), channel.Key(), x.refresh)
	if fails := x.shelves[channel.Key()].Fails; fails != 1 {
		t.Fatalf("Fails = %d, ожидалась 1", fails)
	}
	if keys := x.pending("refresh"); len(keys) != 0 {
		t.Errorf("неудавшийся источник не должен сразу повторяться: %v", keys)
	}
	p.fail.Store(false)
	x.shelves[channel.Key()].FailAt = time.Now().Add(-time.Minute)
	x.update(context.Background(), channel.Key(), x.refresh)
	s := x.shelves[channel.Key()]
	if s.Fails != 0 || len(s.Tracks) != 50 {
		t.Errorf("после успеха: Fails=%d, треков %d", s.Fails, len(s.Tracks))
	}
}

func TestPerformers(t *testing.T) {
	cases := []struct {
		track domain.Track
		want  []string
	}{
		{domain.Track{Artist: "Artik & Asti, Мот"}, []string{"Artik", "Asti", "Мот"}},
		{domain.Track{Title: "Кино — Пачка сигарет"}, []string{"Кино"}},
		{domain.Track{Title: "Кино - Пачка сигарет (remix)"}, []string{"Кино"}},
		{domain.Track{Artist: "Мот", Title: "Кино - Пачка сигарет"}, []string{"Мот"}}, // тег важнее названия
		{domain.Track{Title: "Пачка сигарет"}, nil},                                   // источник исполнителем не считается
	}
	for _, c := range cases {
		c.track.Source = channel
		if got := performers(c.track); !slices.Equal(got, c.want) {
			t.Errorf("%q / %q: исполнители %q, ожидалось %q", c.track.Artist, c.track.Title, got, c.want)
		}
	}
}

func TestIndexSummary(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	older := makeTracks(3)
	older[0].Artist, older[1].Artist, older[2].Artist = "Кино", "Кино", "Мумий Тролль"
	older[2].Title = "Владивосток 2002"
	newer := makeTracks(2) // другой канал: те же номера постов, но более новые даты
	for i := range newer {
		newer[i].Source = user
		newer[i].Date = older[0].Date.Add(time.Hour)
		newer[i].Artist = "Кино"
	}
	seed(x, channel, older)
	seed(x, user, newer)

	// «Кино» встречается чаще, а его первый трек — из первого по порядку канала.
	if artists := x.Artists(10); len(artists) != 2 || artists[0].Name != "Кино" || artists[0].Count != 4 || artists[1].Name != "Мумий Тролль" {
		t.Errorf("исполнители %+v", artists)
	} else if artists[0].Track.ID != older[0].ID {
		t.Errorf("у исполнителя должен быть его трек для обложки: %+v", artists[0].Track)
	}
	if got := x.ByArtist("Мумий Тролль"); len(got) != 1 || got[0].Title != "Владивосток 2002" {
		t.Errorf("ByArtist: %d треков", len(got))
	}
	// Полки достаточно первых n треков: более новый второй канал встаёт первым.
	latest := x.Latest(3)
	if len(latest) != 3 || latest[0].Source != user || latest[1].Source != user || latest[2].Source != channel {
		t.Errorf("Latest должен идти от самого нового: %+v", latest)
	}
	// «Играть всё» на полке «Новинки» ставит всю коллекцию, а не видимые полки.
	all := x.LatestAll()
	if len(all) != 5 || all[0].Source != user || all[4].Source != channel {
		t.Errorf("LatestAll должен отдать все %d треков от самых новых, а отдал %d", 5, len(all))
	}
	stats := x.Stats()
	if len(stats) != 2 || stats[0].Source != channel || stats[0].Count != 3 {
		t.Errorf("Stats %+v", stats)
	}
}

// Подборки по настроению узнают треки по началу слова: «сна» находит «сна» и
// «сначала», но не «весну».
func TestAnyMatchesWordStart(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	tracks := []domain.Track{
		{ID: "d1", Title: "Весна", Artist: "Кино"},
		{ID: "d2", Title: "Песни для сна", Artist: "Кто-то"},
		{ID: "d3", Title: "Сначала", Artist: "Кто-то"},
		{ID: "d4", Title: "Перезвон", Artist: "Кто-то"},
	}
	for i := range tracks {
		tracks[i].Source = channel
	}
	seed(x, channel, tracks)
	if ids := keys(x.Any("сна")); !slices.Equal(ids, []string{"d2", "d3"}) {
		t.Errorf("Any(«сна») = %v, ожидалось d2 и d3", ids)
	}
	if got := x.Counts([][]string{{"сна"}, {"весн", "перезв"}, {"нет такого слова"}}); !slices.Equal(got, []int{2, 2, 0}) {
		t.Errorf("Counts = %v, ожидалось [2 2 0]", got)
	}
	// Название источника тоже участвует — канал рок-архива складывает треки в «Рок».
	rock := domain.Source{ID: 7, Kind: domain.SourceChannel, Title: "Rock Archive"}
	seed(x, rock, []domain.Track{{ID: "d5", Title: "Шоссе", Source: rock}})
	if ids := keys(x.Any("рок", "rock")); !slices.Equal(ids, []string{"d5"}) {
		t.Errorf("Any по названию канала = %v, ожидалось d5", ids)
	}
}

func TestSearchLocalFindsTitleAndArtist(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	tracks := []domain.Track{
		{ID: "d1", Title: "Пачка сигарет", Artist: "Кино", Duration: 4 * time.Minute},
		{ID: "d2", Title: "Пачка сигарет (cover)", Artist: "Другие", Duration: 4 * time.Minute},
		{ID: "d3", Title: "Пачка сигарет", Artist: "Кино", Duration: 20 * time.Second},
		{ID: "d4", Title: "Северный свет", Artist: "Полярные Огни", Duration: 4 * time.Minute},
	}
	for i := range tracks {
		tracks[i].Source = channel
	}
	seed(x, channel, tracks)
	// Обе «Пачки» начинаются с запроса и обе похожи на песню — порядок между
	// ними решает свежесть; обрывок всегда в конце.
	ids := keys(x.SearchLocal("пачка сигарет"))
	if len(ids) != 3 || ids[2] != "d3" || !(ids[0] == "d1" && ids[1] == "d2" || ids[0] == "d2" && ids[1] == "d1") {
		t.Errorf("по названию %v", ids)
	}
	if ids := keys(x.SearchLocal("кино сигарет")); !slices.Equal(ids, []string{"d1", "d3"}) {
		t.Errorf("по всем словам %v", ids)
	}
	if got := x.SearchLocal("   "); got != nil {
		t.Errorf("пустой запрос не должен ничего находить: %d", len(got))
	}
}

func TestDropAndClearRemoveFiles(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(50)}
	x := NewIndex(p, t.TempDir())
	x.SetSources([]domain.Source{saved, channel})
	x.update(context.Background(), channel.Key(), x.refresh)
	x.flush()
	for _, name := range []string{shelfFile(channel), "catalog.json"} {
		if _, err := os.Stat(x.file(name)); err != nil {
			t.Fatalf("%s не сохранён: %v", name, err)
		}
	}

	x.Drop(channel)
	if got := x.Shelf(channel); got != nil {
		t.Errorf("после Drop полка = %d треков", len(got))
	}
	if _, err := os.Stat(x.file(shelfFile(channel))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("файл полки не удалён: %v", err)
	}
	if srcs := x.Sources(); len(srcs) != 1 || srcs[0] != saved {
		t.Errorf("после Drop остались %v", srcs)
	}

	x.update(context.Background(), saved.Key(), x.refresh)
	x.flush()
	if _, err := os.Stat(x.file("catalog.json")); err != nil {
		t.Fatalf("каталог не сохранён: %v", err)
	}
	x.Clear()
	if srcs := x.Sources(); len(srcs) != 0 {
		t.Errorf("после Clear остались %v", srcs)
	}
	if _, err := os.Stat(x.file("catalog.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("каталог не удалён: %v", err)
	}
}

// Запрос, который вернулся уже после удаления источника, не должен вернуть
// полку в индекс.
func TestLateUpdateDoesNotResurrectDroppedSource(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	x.SetSources([]domain.Source{channel})
	x.Drop(channel)
	x.update(context.Background(), channel.Key(), func(_ context.Context, s *shelf) (bool, error) {
		s.Tracks = makeTracks(3)
		return true, nil
	})
	if got := x.Shelf(channel); got != nil {
		t.Errorf("удалённый источник воскрес: %d треков", len(got))
	}
}

// После перезапуска источник, который давно не проверялся, попадает в очередь
// первым.
func TestStaleSourceQueuedAfterRestart(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(2)}
	x := NewIndex(p, t.TempDir())
	x.SetSources([]domain.Source{channel})
	x.update(context.Background(), channel.Key(), x.refresh)
	x.mu.Lock()
	x.shelves[channel.Key()].At = time.Now().Add(-2 * refreshEvery)
	x.mu.Unlock()
	x.flush()
	y := NewIndex(nil, x.dir)
	y.Load()
	if keys := y.pending("refresh"); !slices.Equal(keys, []string{channel.Key()}) {
		t.Errorf("источник, давно не проверявшийся, должен попасть в очередь: %v", keys)
	}
}

// Достройка идёт по кругу: за страницей первого источника следует страница
// второго, а не следующая страница первого — иначе крупный канал надолго
// один занимает выкачку.
func TestDeepenGoesRoundRobin(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(650), more: map[domain.Source][]domain.Track{user: makeTracks(650)}}
	x := NewIndex(p, t.TempDir())
	x.SetSources([]domain.Source{channel, user})
	for range 12 { // знакомство, четыре страницы достройки — дальше музыки не остаётся
		x.step(context.Background())
	}
	got := p.requests()
	if len(got) != 14 || !slices.Equal(got[10:], []domain.Source{channel, user, channel, user}) {
		t.Errorf("порядок запросов %v, ожидалось: пять страниц каждого, затем достройка по кругу", keysOf(got))
	}
}

// Выкачка занимает минуты: индекс сохраняется, не дожидаясь её конца, иначе
// перезапуск посреди неё начинал бы всё заново. Без изменений файлы не пишутся.
func TestFlushDoesNotWaitForIdle(t *testing.T) {
	p := &pagedProvider{tracks: makeTracks(650)}
	x := NewIndex(p, t.TempDir())
	x.SetSources([]domain.Source{channel})
	x.update(context.Background(), channel.Key(), x.refresh) // пять страниц; дальше — достройка
	x.mu.Lock()
	x.lastFlush = time.Now().Add(-flushEvery)
	x.mu.Unlock()

	x.step(context.Background()) // работа ещё есть — сохранение всё равно случается
	shelf, catalog := x.file(shelfFile(channel)), x.file("catalog.json")
	for _, name := range []string{shelf, catalog} {
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("файл не сохранён, пока идёт выкачка: %v", err)
		}
	}
	if !x.More(channel) {
		t.Fatal("в источнике должна оставаться музыка для достройки")
	}

	x.flush() // страница, доставленная step, записывается
	before := [2]time.Time{}
	for i, name := range []string{shelf, catalog} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		before[i] = info.ModTime()
	}
	x.flush() // нечего писать — файлы не трогаются
	for i, name := range []string{shelf, catalog} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(before[i]) {
			t.Errorf("%s перезаписан без изменений", name)
		}
	}
}

// signed — n треков источника src, подписанных именем artist.
func signed(src domain.Source, n int, artist string) []domain.Track {
	tracks := makeTracks(n)
	for i := range tracks {
		tracks[i].Source, tracks[i].Artist = src, artist
	}
	return tracks
}

// Каналы часто ставят в поле исполнителя не имя, а себя: ссылкой, заглушкой
// или названием. Такие подписи не занимают полку «Исполнителей»; музыканты —
// даже те, кому посвящён целый канал, — остаются.
func TestArtistsSkipChannelStamps(t *testing.T) {
	x := NewIndex(nil, t.TempDir())
	stamp := domain.Source{ID: 1, Kind: domain.SourceChannel, Title: "АВТО | Музыка в машину"}
	promo := domain.Source{ID: 2, Kind: domain.SourceChannel, Title: "chvizi"}
	mixed := domain.Source{ID: 3, Kind: domain.SourceChannel, Title: "Новинки"}
	small := domain.Source{ID: 4, Kind: domain.SourceChannel, Title: "Малый канал"}
	fan := domain.Source{ID: 5, Kind: domain.SourceChannel, Title: "Miyagi & Andy Panda"}
	liza := domain.Source{ID: 6, Kind: domain.SourceChannel, Title: "LIZAVET"}
	seed(x, stamp, append(signed(stamp, 120, "Музыка в машину"), signed(stamp, 50, "Кино")...)) // название канала
	seed(x, promo, append(signed(promo, 60, "tg: chvizi"), signed(promo, 40, "Кино")...))       // ссылка
	seed(x, mixed, append(append(signed(mixed, 120, "Кино"), signed(mixed, 100, "Известный")...), signed(mixed, 80, "Мияги")...))
	seed(x, small, append(signed(small, 30, "Малый канал"), signed(small, 20, "<unknown>")...))  // мало треков; заглушка
	seed(x, fan, signed(fan, 150, "Мияги"))                                                      // фан-клуб: имя — не название канала
	seed(x, liza, append(signed(liza, 40, "ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ"), signed(liza, 110, "Скриптоний")...)) // слово подборки на четверти
	seed(x, user, append(signed(user, 150, "Кино"), signed(user, 100, "Один на все")...))        // личный чат: правило не действует

	want := []string{"Кино", "Мияги", "Скриптоний", "Известный", "Один на все", "Малый канал"}
	got := x.Artists(10)
	names := make([]string, len(got))
	for i, a := range got {
		names[i] = a.Name
	}
	if !slices.Equal(names, want) {
		t.Errorf("исполнители %q, ожидалось %q", names, want)
	}
	// Страница исполнителя работает и по скрытому имени: туда ведут строки треков.
	if n := len(x.ByArtist("Музыка в машину")); n != 120 {
		t.Errorf("ByArtist по подписи канала: %d треков, ожидалось 120", n)
	}
}

// Капительные буквы в названиях читаются как обычные — при поиске и в
// подборках: «lizavet» находит «ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ», «музык» — «Муɜыᴋᴀ ʙ ʍᴀɯину».
func TestPlainName(t *testing.T) {
	for given, want := range map[string]string{
		"ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ":       "lizavet music",
		"Муɜыᴋᴀ ʙ ʍᴀɯину":     "музыка в машину",
		"Кино & Мумий Тролль": "кино & мумий тролль",
	} {
		if got := plainName(given); got != want {
			t.Errorf("plainName(%q) = %q, ожидалось %q", given, got, want)
		}
	}
	x := NewIndex(nil, t.TempDir())
	seed(x, channel, signed(channel, 1, "ʟɪᴢᴀᴠᴇᴛ ᴍᴜsɪᴄ"))
	seed(x, user, signed(user, 1, "Муɜыᴋᴀ ʙ ʍᴀɯину"))
	if got := x.SearchLocal("Lizavet"); len(got) != 1 || got[0].Source != channel {
		t.Errorf("поиск «Lizavet»: %d результатов, ожидался один — трек первого канала", len(got))
	}
	if got := x.Any("музык"); len(got) != 1 || got[0].Source != user {
		t.Errorf("подборка «музык»: %d треков, ожидался один — из второго источника", len(got))
	}
	// Слово начинается и после знака: заглушка в угловых скобках узнаётся как
	// заглушка и не становится исполнителем, даже редким.
	seed(x, saved, signed(saved, 1, "<Unknown>"))
	artists := x.Artists(10)
	if len(artists) != 2 {
		t.Errorf("исполнители %v: заглушка не должна попадать в список, а два стилизованных имени — должны", artists)
	}
}

// keysOf — ключи источников одной строкой: для сообщений об ошибке.
func keysOf(sources []domain.Source) []string {
	keys := make([]string, len(sources))
	for i, s := range sources {
		keys[i] = s.Key()
	}
	return keys
}

// benchIndex — индекс на 35 тысяч треков, как у реального аккаунта после
// выкачки: названия из обычных слов, исполнители повторяются.
func benchIndex() *Index {
	x := NewIndex(nil, "")
	words := []string{"Любовь", "ночь", "дорога", "сердце", "wind", "rain", "море", "огонь"}
	for s := range 35 {
		src := domain.Source{ID: int64(s + 1), Kind: domain.SourceChannel, Title: "Музыка"}
		tracks := makeTracks(1000)
		for i := range tracks {
			tracks[i].Source = src
			tracks[i].Title = words[i%len(words)] + " " + words[(i/8)%len(words)] + " " + strconv.Itoa(i)
			tracks[i].Artist = "Исполнитель " + strconv.Itoa(i%400)
		}
		seed(x, src, tracks)
	}
	// Как после Load и выкачки: поисковые строки треков рассчитаны заранее.
	x.mu.Lock()
	for _, s := range x.shelves {
		s.Text = textOf(s.Tracks)
	}
	x.mu.Unlock()
	return x
}

// Поиск идёт на каждое нажатие клавиши, сводка главной — на каждое изменение
// индекса: то и другое должно укладываться в кадр.
func BenchmarkSearchLocal(b *testing.B) {
	x := benchIndex()
	for range b.N {
		x.SearchLocal("любовь ночь")
	}
}

func BenchmarkArtists(b *testing.B) {
	x := benchIndex()
	for range b.N {
		x.Artists(14)
	}
}

func BenchmarkCounts(b *testing.B) {
	x := benchIndex()
	groups := make([][]string, 14)
	for i := range groups {
		groups[i] = []string{"люб", "нощ", "дорог", "сердц", "wind", "rain", "мор", "огон"}
	}
	for range b.N {
		x.Counts(groups)
	}
}
