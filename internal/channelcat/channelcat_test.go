package channelcat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestParseTLGRM: из карточек берутся имя пользователя, название, описание и
// подписчики; реклама между карточками и посторонние ссылки после списка
// каналом не считаются.
func TestParseTLGRM(t *testing.T) {
	body := fixture(t, "tlgrm.html")
	got := parseTLGRM(body)
	want := []struct {
		username, title string
		subscribers     int
	}{
		{"tapokmusic", "RADIO TAPOK (Официальный канал)", 104267},
		{"muzyka_xmusix", "Музика | Ремиксы | Треки", 637155},
		{"rutv_news", "РУ.ТВ", 22412}, // с галочкой «официальный канал» в заголовке
		{"classmus", "Классическая музыка", 16195},
		{"rnb_soul_test", "R&B | Soul", 12}, // сущность &amp; раскрыта
	}
	if len(got) != len(want) {
		t.Fatalf("каналов %d, надо %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Username != w.username || got[i].Title != w.title || got[i].Subscribers != w.subscribers {
			t.Errorf("карточка %d: %+v, надо %+v", i, got[i], w)
		}
		if got[i].Site != "tlgrm" || got[i].About == "" {
			t.Errorf("карточка %d: сайт %q, описание %q", i, got[i].Site, got[i].About)
		}
	}
	if !strings.Contains(got[3].About, "мировой культуры") || strings.Contains(got[3].About, "<p>") {
		t.Errorf("описание с разметкой и неразрывным пробелом: %q", got[3].About)
	}
	if tlgrmLastPage(body) != 7 {
		t.Errorf("последняя страница %d, надо 7", tlgrmLastPage(body))
	}
	if tlgrmLastPage([]byte("<html></html>")) != 1 {
		t.Error("без числа страниц остаётся одна")
	}
}

// TestParseTGreef: карточки подборки — ссылка, название, описание, рубрики и
// подписчики; статьи из «популярного» в подборку не попадают. Статья даёт имя
// канала, карточка — остальное.
func TestParseTGreef(t *testing.T) {
	cards := parseTGreefList(fixture(t, "tgreef-list.html"))
	if len(cards) != 3 {
		t.Fatalf("карточек %d, надо 3: %+v", len(cards), cards)
	}
	first := cards[0]
	if first.URL != "https://tgreef.com/31510-moroshkovoe-solnce-avtorskaja-pesnja.html" ||
		first.Title != "Морошковое солнце - авторская песня" || first.Subscribers != 209 || first.About == "" {
		t.Errorf("первая карточка: %+v", first)
	}
	if want := []string{"Живая музыка", "Бард", "Шансон", "Акустическая баллада"}; !slices.Equal(first.Tags, want) {
		t.Errorf("рубрики %v, надо %v", first.Tags, want)
	}
	if cards[1].Subscribers != 1400 || !slices.Equal(cards[1].Tags, []string{"Музыка"}) {
		t.Errorf("вторая карточка: %d подписчиков, рубрики %v", cards[1].Subscribers, cards[1].Tags)
	}
	if cards[2].Title != "Девушки & Техно - Музыка | TECHNOGIR" || cards[2].Subscribers != 0 {
		t.Errorf("третья карточка: %+v", cards[2])
	}

	ch, ok := parseTGreefArticle(fixture(t, "tgreef-article.html"))
	if !ok {
		t.Fatal("статья не разобралась")
	}
	if !strings.EqualFold(ch.Username, "Cloudberrysun") || ch.Site != "tgreef" {
		t.Errorf("имя пользователя %q, сайт %q", ch.Username, ch.Site)
	}
	if strings.Contains(ch.Title, "Telegram Канал") || ch.About == "" {
		t.Errorf("название %q, описание %q", ch.Title, ch.About)
	}
	ch.merge(first)
	if ch.Subscribers != 209 || !slices.Equal(ch.Tags, first.Tags) || ch.Title != first.Title || ch.About != first.About {
		t.Errorf("после карточки: %+v", ch)
	}

	// Бот каналом не считается; по ссылке-приглашению по имени не подписаться.
	for _, body := range []string{
		`<title>Telegram Канал Оживление</title><article class="fullstory"><a href="https://t.me/Erofy64Bot">Подписаться</a></article>`,
		`<article class="fullstory"><a href="https://t.me/+AbCdEf123">Подписаться</a></article>`,
		`<title>Пусто</title>`,
	} {
		if _, ok := parseTGreefArticle([]byte(body)); ok {
			t.Errorf("не канал: %s", body)
		}
	}
}

// TestMatches: поиск — каждое слово запроса в названии, имени, описании или
// рубриках, без учёта регистра.
func TestMatches(t *testing.T) {
	ch := Channel{Username: "SPHDeep", Title: "Sound Park House Deep", About: "Дом и глубокие звуки", Tags: []string{"Deep House", "Клубная"}}
	for _, q := range []string{"", "  ", "sound", "DEEP house", "@sphdeep sph", "клубн"} {
		if !ch.Matches(q) {
			t.Errorf("%q должен находить", q)
		}
	}
	for _, q := range []string{"техно", "sound rock", "sphdeepp", "deep!"} {
		if ch.Matches(q) {
			t.Errorf("%q не должен находить", q)
		}
	}
}

func TestParseCount(t *testing.T) {
	for raw, want := range map[string]int{
		"104,267": 104267, "637 155": 637155, "12": 12,
		"1.4K": 1400, "1.1k": 1100, "2.3M": 2300000, "9K": 9000,
		"": 0, "—": 0, "K": 0,
	} {
		if got := parseCount(raw); got != want {
			t.Errorf("parseCount(%q) = %d, надо %d", raw, got, want)
		}
	}
}

func TestCleanHTML(t *testing.T) {
	if got := cleanHTML("<p>A&amp;B&nbsp;x</p>\n  y</p>\n"); got != "A&B x y" {
		t.Errorf("cleanHTML: %q", got)
	}
	if got := cutHTML(strings.Repeat("я", aboutLimit+50)); len([]rune(got)) != aboutLimit || !strings.HasSuffix(got, "…") {
		t.Errorf("cutHTML: %d знаков", len([]rune(got)))
	}
	for raw, want := range map[string]string{
		"Telegram Канал RADIO TAPOK":             "RADIO TAPOK",
		"Telegram-канал Deep House":              "Deep House",
		"\n Канал Телеграмм Морошковое солнце\n": "Морошковое солнце",
		"Telegram Канал Девушки &amp; Техно":     "Девушки & Техно",
		"Канал Telegram &amp; Co":                "& Co",
	} {
		if got := channelTitle(raw); got != want {
			t.Errorf("channelTitle(%q) = %q, надо %q", raw, got, want)
		}
	}
}

// TestFetchSorting: итог отсортирован по подписчикам, без числа — в конце;
// боты и повторяющиеся имена в каталог не попадают.
func TestFetchSorting(t *testing.T) {
	got := sortChannels([]Channel{
		{Username: "small", Subscribers: 12}, {Username: "none"}, {Username: "big", Subscribers: 9000}, {Username: "mid", Subscribers: 300},
	})
	want := []string{"big", "mid", "small", "none"}
	for i := range want {
		if got[i].Username != want[i] {
			t.Fatalf("порядок %v, надо %v", got, want)
		}
	}
	for _, name := range []string{"SomeBot", "radio_bot", "bot"} {
		if !isBot(name) {
			t.Errorf("%s — бот", name)
		}
	}
	for _, name := range []string{"botschannel", "musicbotic", "radiobotik"} {
		if isBot(name) {
			t.Errorf("%s — не бот", name)
		}
	}
}

// TestGetHostAllowlist: ходить можно только на узлы каталогов по http/https —
// остальное отклоняется до запроса.
func TestGetHostAllowlist(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/x",
		"http://localhost/x",
		"https://10.0.0.1/x",
		"https://[::1]/x",
		"https://evil.example.com/x",
		"https://tlgrm.ru.evil.example.com/x",
		"https://user:pass@tlgrm.ru/x",
		"ftp://tlgrm.ru/x",
		"file:///etc/passwd",
	} {
		if _, err := get(context.Background(), newFetcher(), raw); err == nil {
			t.Errorf("%s: запрос должен отклоняться", raw)
		}
	}
	first, err := http.NewRequest(http.MethodGet, "https://tlgrm.ru/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Перенаправление проверяется тем же правилом, что и исходный адрес.
	for raw, ok := range map[string]bool{"https://tlgrm.ru/channels/music?page=2": true, "https://evil.example.com/x": false} {
		next, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkRedirect(next, []*http.Request{first}); (err == nil) != ok {
			t.Errorf("перенаправление на %s: %v", raw, err)
		}
	}
	if err := checkRedirect(first, make([]*http.Request, 5)); err == nil {
		t.Error("бесконечные перенаправления должны отклоняться")
	}
	u, err := url.Parse("https://www.tgreef.com/x")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkURL(u); err != nil {
		t.Errorf("разрешённый узел отклонён: %v", err)
	}
}

// TestReservedAddr: частные, кольцевые и служебные адреса запрещены.
func TestReservedAddr(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.1.1", "0.0.0.0", "0.1.2.3",
		"100.64.0.1", "198.18.0.1", "240.0.0.1", "224.0.0.1", "255.255.255.255", "::1", "fd00::1",
		"fe80::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "2001:db8::1", "64:ff9b::a00:1",
	} {
		if !reservedAddr(netip.MustParseAddr(raw)) {
			t.Errorf("%s должен быть запрещён", raw)
		}
	}
	for _, raw := range []string{"104.26.0.1", "8.8.8.8", "2606:4700::6810:1", "2a00:1450:4001:81b::200e"} {
		if reservedAddr(netip.MustParseAddr(raw)) {
			t.Errorf("%s публичный, запрещать нельзя", raw)
		}
	}
	if err := control("", "127.0.0.1:443", nil); err == nil {
		t.Error("соединение с кольцевым адресом должно отклоняться")
	}
	if err := control("", "104.26.0.1:443", nil); err != nil {
		t.Errorf("публичный адрес отклонён: %v", err)
	}
}

// TestCatalogCacheFresh: свежий кэш отдаётся сразу — сеть не трогается.
func TestCatalogCacheFresh(t *testing.T) {
	path := t.TempDir() + "/catalog.json"
	data := struct {
		Fetched  time.Time `json:"fetched"`
		Channels []Channel `json:"channels"`
	}{Fetched: time.Now().Add(time.Hour), Channels: []Channel{{Username: "a", Title: "А", Site: "tlgrm"}}}
	if err := writeJSON(path, data); err != nil {
		t.Fatal(err)
	}
	got, stale, err := Open(path).Channels(context.Background(), nil)
	if err != nil || stale || len(got) != 1 || got[0].Username != "a" {
		t.Errorf("кэш: %v, stale %v, %v", got, stale, err)
	}
	// Кэш, который не читается, — как будто его и не было.
	if err := os.WriteFile(path, []byte(`{"fetched":"x","subscribers":"104"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // сети в тесте нет: отмена до первого запроса
	if got, _, err := Open(path).Channels(ctx, nil); err == nil || len(got) != 0 {
		t.Errorf("испорченный кэш: %v, %v", got, err)
	}
}

// writeJSON — файл кэша для теста.
func writeJSON(path string, data any) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	return enc.Encode(data)
}
