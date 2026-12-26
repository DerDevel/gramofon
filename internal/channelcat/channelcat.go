// Package channelcat — каталоги музыкальных каналов с сайтов-подборок
// tlgrm.ru и tgreef.com: приложение забирает списки публичных каналов и
// предлагает добавить их в источники прямо из приложения. Списки кэшируются
// на сутки: сайты дёргаются нечасто, а каталог открывается и без сети — из
// вчерашней копии.
package channelcat

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gramofon/internal/jsonfile"
)

// Адреса подборок и пределы: оба сайта листаются по страницам, но приложение
// забирает верх подборки — tlgrm отсортирован по подписчикам, tgreef по
// свежести, — а не весь сайт целиком.
const (
	tlgrmURL   = "https://tlgrm.ru/channels/music"
	tgreefURL  = "https://tgreef.com/channels/music-channels/"
	tgreefPage = "https://tgreef.com/channels/music-channels/page/%d/"

	maxTLGRMPage  = 8 // страниц tlgrm; сколько их на самом деле, называет первая
	maxTGreefPage = 2 // страницы подборки tgreef: около сорока свежих статей
	articleBatch  = 6 // статей tgreef между докладами о прогрессе
	pageGap       = 250 * time.Millisecond
	articleGap    = 200 * time.Millisecond
	requestLimit  = 20 * time.Second
	staleAfter    = 24 * time.Hour
	maxBody       = 4 << 20 // страница больше четырёх мегабайт — не наша
	aboutLimit    = 200     // обрезка описания для строки каталога
)

// allowedHosts — узлы, куда разрешено ходить: любой другой хост — ошибка,
// что бы ни пришло в запросе или в перенаправлении.
var allowedHosts = map[string]bool{
	"tlgrm.ru": true, "www.tlgrm.ru": true,
	"tgreef.com": true, "www.tgreef.com": true,
}

// Channel — канал из каталога: то, чего Telegram не знает до добавления.
type Channel struct {
	Username    string   `json:"username"`
	Title       string   `json:"title"`
	About       string   `json:"about,omitempty"`
	Tags        []string `json:"tags,omitempty"` // рубрики статьи tgreef
	Subscribers int      `json:"subscribers,omitempty"`
	Site        string   `json:"site"` // «tlgrm» | «tgreef»
}

// Matches — попадает ли канал в поиск: каждое слово запроса (без учёта
// регистра и «@» в начале) встречается в названии, имени пользователя,
// описании или рубриках.
func (c Channel) Matches(query string) bool {
	hay := strings.ToLower(c.Title + "\n" + c.Username + "\n" + c.About + "\n" + strings.Join(c.Tags, "\n"))
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(hay, strings.TrimPrefix(word, "@")) {
			return false
		}
	}
	return true
}

// Catalog — список каналов с кэшем на сутки в каталоге данных.
type Catalog struct {
	path string

	mu       sync.Mutex
	channels []Channel
	fetched  time.Time
	loaded   bool
}

// Open читает вчерашний кэш, если он есть.
func Open(path string) *Catalog {
	c := &Catalog{path: path}
	var data struct {
		Fetched  time.Time `json:"fetched"`
		Channels []Channel `json:"channels"`
	}
	if err := jsonfile.Read(path, &data); err == nil && data.Fetched.After(time.Now().Add(-staleAfter)) {
		c.channels, c.fetched, c.loaded = data.Channels, data.Fetched, true
	}
	return c
}

// Channels — текущий список. Свежий кэш отдаётся сразу; иначе список
// скачивается, и по ходу загрузки накопленное приходит в progress — интерфейс
// показывает каналы, не дожидаясь конца. При неудачном обновлении отдаётся
// устаревший (второе значение «список устарел»). Если обновление оборвалось
// на середине, вернётся собранное вместе с ошибкой — такой список в кэш не
// попадает. Ошибка без списка — лишь когда каталога нет вовсе.
func (c *Catalog) Channels(ctx context.Context, progress func([]Channel)) (channels []Channel, stale bool, err error) {
	c.mu.Lock()
	if c.loaded && time.Since(c.fetched) < staleAfter {
		out := slices.Clone(c.channels)
		c.mu.Unlock()
		return out, false, nil
	}
	c.mu.Unlock()

	fresh, ferr := Fetch(ctx, progress)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case ferr != nil && len(fresh) > 0:
		return fresh, false, ferr // обрыв по дороге: отдать собранное, кэш не трогать
	case ferr != nil && c.loaded:
		return slices.Clone(c.channels), true, nil // сеть пропала — показываем вчерашний
	case ferr != nil:
		return nil, false, ferr
	}
	c.channels, c.fetched, c.loaded = fresh, time.Now(), true
	c.save(fresh)
	return slices.Clone(fresh), false, nil
}

// save пишет кэш на диск; mu удерживается.
func (c *Catalog) save(channels []Channel) {
	data := struct {
		Fetched  time.Time `json:"fetched"`
		Channels []Channel `json:"channels"`
	}{Fetched: c.fetched, Channels: channels}
	if werr := jsonfile.Write(c.path, data, 0o600); werr != nil {
		fmt.Println("не удалось сохранить каталог каналов:", werr)
	}
}

// Fetch забирает оба каталога и по ходу дела отдаёт накопленное в progress.
// Сначала tlgrm: страницы с карточками идут по очереди, и каждая сразу видна
// в приложении. Затем tgreef: карточки подборки дают название, описание,
// рубрики и подписчиков, а имя канала написано только в статье — статьи
// читаются по одной, не спеша. Дубли по имени пользователя остаются от
// первого источника. Итог отсортирован по числу подписчиков.
func Fetch(ctx context.Context, progress func([]Channel)) ([]Channel, error) {
	f := newFetcher()
	var (
		out  []Channel
		errs []error
		seen = map[string]bool{}
	)
	add := func(ch Channel) bool {
		key := strings.ToLower(ch.Username)
		if key == "" || seen[key] || isBot(key) {
			return false
		}
		seen[key] = true
		out = append(out, ch)
		return true
	}
	report := func() {
		if progress != nil {
			progress(sortChannels(slices.Clone(out)))
		}
	}

	pages := 1
	for page := 1; page <= min(pages, maxTLGRMPage) && ctx.Err() == nil; page++ {
		raw := tlgrmURL
		if page > 1 {
			time.Sleep(pageGap)
			raw = fmt.Sprintf("%s?page=%d", tlgrmURL, page)
		}
		body, err := get(ctx, f, raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("tlgrm: %w", err))
			break
		}
		if page == 1 {
			pages = tlgrmLastPage(body)
		}
		fresh := 0
		for _, ch := range parseTLGRM(body) {
			if add(ch) {
				fresh++
			}
		}
		if fresh == 0 {
			break // сайт больше ничего не показал
		}
		report()
	}

	var cards []tgreefCard
	for page := 1; page <= maxTGreefPage && ctx.Err() == nil; page++ {
		raw := tgreefURL
		if page > 1 {
			time.Sleep(pageGap)
			raw = fmt.Sprintf(tgreefPage, page)
		}
		body, err := get(ctx, f, raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("tgreef: %w", err))
			break
		}
		cards = append(cards, parseTGreefList(body)...)
	}
	for i, card := range cards {
		if ctx.Err() != nil {
			break
		}
		body, err := get(ctx, f, card.URL)
		if err != nil {
			continue // одна статья не стоит всего каталога
		}
		if article, ok := parseTGreefArticle(body); ok {
			article.merge(card)
			add(article)
		}
		if (i+1)%articleBatch == 0 {
			report()
		}
		time.Sleep(articleGap)
	}
	if ctx.Err() != nil {
		errs = append(errs, ctx.Err()) // список неполный — в кэше ему не место
	}
	if len(out) == 0 {
		return nil, errors.Join(errs...)
	}
	final := sortChannels(out)
	report()
	return final, errors.Join(errs...)
}

// sortChannels — по убыванию подписчиков; каналы без числа остаются в том
// порядке, в каком их перечислил сайт.
func sortChannels(channels []Channel) []Channel {
	slices.SortStableFunc(channels, func(a, b Channel) int { return cmp.Compare(b.Subscribers, a.Subscribers) })
	return channels
}

// isBot — имя пользователя бота: Telegram требует, чтобы оно оканчивалось
// на «bot». Бот музыкальных каналов не ведёт, в источники он не годится.
func isBot(username string) bool { return strings.HasSuffix(strings.ToLower(username), "bot") }

// ---- Сеть ------------------------------------------------------------------

// fetcher — пара клиентов: прямое соединение сверяется по IP перед тем, как
// пакет уйдёт в сеть; соединение через прокси из окружения — только по хосту,
// потому что адрес цели при прокси выбирает прокси.
type fetcher struct {
	direct, proxied *http.Client
}

func newFetcher() *fetcher {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	direct := base.Clone()
	direct.Proxy = nil
	direct.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: control}).DialContext
	return &fetcher{
		direct:  &http.Client{Timeout: requestLimit, Transport: direct, CheckRedirect: checkRedirect},
		proxied: &http.Client{Timeout: requestLimit, Transport: base, CheckRedirect: checkRedirect},
	}
}

// checkRedirect — каждый шаг перенаправления проходит ту же проверку, что и
// исходный адрес: сайт не должен увести запрос на другой узел.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("слишком много перенаправлений")
	}
	return checkURL(req.URL)
}

// checkURL — адрес, куда разрешено идти: схема http/https, без учётных данных,
// хост из белого списка. В нём только публичные имена, так что localhost,
// кольцевые, частные и зарезервированные адреса отвергаются уже здесь.
func checkURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("схема %q не поддерживается", u.Scheme)
	}
	if u.User != nil {
		return errors.New("учётные данные в адресе не поддерживаются")
	}
	if !allowedHosts[strings.ToLower(u.Hostname())] {
		return fmt.Errorf("узел %q не в белом списке", u.Hostname())
	}
	return nil
}

// control — вызывается перед соединением: IP цели не должен оказаться адресом
// этого компьютера, частной сети или служебным — имя могло отрезолвиться
// куда угодно.
func control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("неожиданный адрес соединения %q", address)
	}
	if reservedAddr(addr.Unmap()) {
		return fmt.Errorf("соединение с %s запрещено", host)
	}
	return nil
}

// reservedAddr — адрес этого компьютера, частной сети или служебного диапазона.
func reservedAddr(a netip.Addr) bool {
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return true
	}
	return slices.ContainsFunc(reservedPrefixes, func(p netip.Prefix) bool { return p.Contains(a) })
}

// reservedPrefixes — «серые» диапазоны, которые IsGlobalUnicast ещё пропускает.
var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // «этот» узел
	netip.MustParsePrefix("100.64.0.0/10"), // Carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),  // служебный IETF
	netip.MustParsePrefix("198.18.0.0/15"), // измерения
	netip.MustParsePrefix("240.0.0.0/4"),   // зарезервировано
	netip.MustParsePrefix("2001:db8::/32"), // документация
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64: за ним может быть частная сеть
}

// get — страница только с разрешённых узлов, размер ответа ограничен.
func get(ctx context.Context, f *fetcher, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Gramofon)")
	client := f.direct
	if proxy, _ := http.ProxyFromEnvironment(req); proxy != nil {
		client = f.proxied
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("статус %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

// ---- Разбор страниц --------------------------------------------------------

// Регулярки разбора. Страницы — человеческие, без сюрпризов вложенности,
// поэтому карточки вырезаются по именам классов.
var (
	tlgrmCard = regexp.MustCompile(`<(?:div|section|article)\b[^>]*\bclass="channel-card(?:[ "])`)
	tlgrmUser = regexp.MustCompile(`tlgrm\.ru/channels/@([A-Za-z0-9_]+)`)
	// Заголовок без верифицированной галочки: значок стоит внутри <a>.
	tlgrmTitle = regexp.MustCompile(`channel-card__title[^>]*>\s*<a[^>]*>([^<]+)`)
	tlgrmAbout = regexp.MustCompile(`(?s)channel-card__description[^>]*>(.*?)</div>`)
	tlgrmSubs  = regexp.MustCompile(`channel-card__subscribers">([^<]+)<`)
	tlgrmLast  = regexp.MustCompile(`data-last-page="(\d+)"`)

	tgreefItem  = regexp.MustCompile(`class="[^"]*\bjs-infinite-item\b[^"]*"`)
	tgreefLink  = regexp.MustCompile(`href="(https://tgreef\.com/\d+-[a-z0-9-]+\.html)"`)
	tgreefTitle = regexp.MustCompile(`(?s)<a[^>]*class="title[" ][^>]*>(.*?)</a>`)
	tgreefAbout = regexp.MustCompile(`(?s)class="shortstory[^"]*"[^>]*>(.*?)</div>`)
	tgreefTags  = regexp.MustCompile(`(?s)class="tags[^"]*"[^>]*>(.*?)</div>`)
	tgreefTag   = regexp.MustCompile(`>([^<>]+)</(?:span|a)>`)
	tgreefSubs  = regexp.MustCompile(`([\d.,]+\s*[KMkm]?)</span>\s*подписчиков`)

	tgreefFull  = regexp.MustCompile(`(?s)<article class="fullstory[^"]*".*?</article>`)
	tgreefUser  = regexp.MustCompile(`https://t\.me/([A-Za-z0-9_]+)`)
	tgreefName  = regexp.MustCompile(`<title>([^<]+)</title>`)
	tgreefDescr = regexp.MustCompile(`<meta name="description" content="([^"]+)"`)

	htmlTag     = regexp.MustCompile(`<[^>]*>`)
	htmlSpaces  = regexp.MustCompile(`[\s\x{00a0}]+`)
	htmlDigits  = regexp.MustCompile(`[^\d]`)
	htmlCompact = regexp.MustCompile(`^\s*([\d.,]+)\s*([KkMm])\s*$`)
)

// parseTLGRM — карточки каналов: имя пользователя в ссылке карточки. Между
// ними стоит реклама — те же карточки с пометкой promoted и ссылкой любого
// вида: это не каналы рубрики, и они пропускаются.
func parseTLGRM(body []byte) []Channel {
	var out []Channel
	for _, card := range tlgrmCard.Split(string(body), -1)[1:] {
		// Описание — конец карточки: что за ним (реклама, подвал), каналу не
		// принадлежит.
		if end := tlgrmAbout.FindStringIndex(card); end != nil {
			card = card[:end[1]]
		}
		if strings.Contains(card[:min(len(card), 60)], "--promoted") || strings.Contains(card, "channel-card__promo-label") {
			continue
		}
		m := tlgrmUser.FindStringSubmatch(card)
		if m == nil {
			continue // приватная ссылка-приглашение: по имени не подписаться
		}
		ch := Channel{Username: m[1], Site: "tlgrm"}
		if t := tlgrmTitle.FindStringSubmatch(card); t != nil {
			ch.Title = cleanHTML(t[1])
		}
		if a := tlgrmAbout.FindStringSubmatch(card); a != nil {
			ch.About = cutHTML(a[1])
		}
		if sb := tlgrmSubs.FindStringSubmatch(card); sb != nil {
			ch.Subscribers = parseCount(sb[1])
		}
		out = append(out, ch)
	}
	return out
}

// tlgrmLastPage — сколько страниц называет сайт; 1, если не сказал.
func tlgrmLastPage(body []byte) int {
	m := tlgrmLast.FindSubmatch(body)
	if m == nil {
		return 1
	}
	n, _ := strconv.Atoi(string(m[1]))
	return max(n, 1)
}

// tgreefCard — карточка статьи в подборке: всё о канале, кроме его имени.
type tgreefCard struct {
	URL         string
	Title       string
	About       string
	Tags        []string
	Subscribers int
}

// parseTGreefList — карточки статей страницы подборки. Брать только их: в
// боковой колонке тех же страниц перечислены «популярные» статьи сайта —
// вперемешку с ботами, стикерами и прочим, что музыкой не является.
func parseTGreefList(body []byte) []tgreefCard {
	var out []tgreefCard
	seen := map[string]bool{}
	for _, item := range tgreefItem.Split(string(body), -1)[1:] {
		if i := strings.Index(item, "</article>"); i >= 0 {
			item = item[:i] // карточка целиком внутри article
		}
		m := tgreefLink.FindStringSubmatch(item)
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		card := tgreefCard{URL: m[1]}
		if t := tgreefTitle.FindStringSubmatch(item); t != nil {
			card.Title = cleanHTML(t[1])
		}
		if a := tgreefAbout.FindStringSubmatch(item); a != nil {
			card.About = cutHTML(a[1])
		}
		if tags := tgreefTags.FindStringSubmatch(item); tags != nil {
			for _, tag := range tgreefTag.FindAllStringSubmatch(tags[1], -1) {
				if name := cleanHTML(tag[1]); name != "" && !slices.Contains(card.Tags, name) {
					card.Tags = append(card.Tags, name)
				}
			}
		}
		if sb := tgreefSubs.FindStringSubmatch(item); sb != nil {
			card.Subscribers = parseCount(sb[1])
		}
		out = append(out, card)
	}
	return out
}

// parseTGreefArticle — имя канала из статьи: ссылка t.me внутри самого текста
// (в «похожих» ниже могут быть и другие каналы). Боты и приватные каналы со
// ссылкой-приглашением вместо имени — не каналы каталога.
func parseTGreefArticle(body []byte) (Channel, bool) {
	text := string(body)
	if full := tgreefFull.FindString(text); full != "" {
		text = full
	}
	m := tgreefUser.FindStringSubmatch(text)
	if m == nil || isBot(m[1]) {
		return Channel{}, false
	}
	ch := Channel{Username: m[1], Site: "tgreef"}
	if t := tgreefName.FindStringSubmatch(string(body)); t != nil {
		ch.Title = channelTitle(t[1])
	}
	if a := tgreefDescr.FindStringSubmatch(string(body)); a != nil {
		ch.About = cutHTML(a[1])
	}
	return ch, true
}

// merge — карточка подборки знает о канале больше статьи: у неё описание без
// повтора названия, рубрики и число подписчиков.
func (c *Channel) merge(card tgreefCard) {
	if card.Title != "" {
		c.Title = card.Title
	}
	if card.About != "" {
		c.About = card.About
	}
	c.Tags, c.Subscribers = card.Tags, card.Subscribers
}

// channelTitle — название канала из заголовка статьи без униформы «Telegram Канал …».
func channelTitle(s string) string {
	s = strings.TrimSpace(html.UnescapeString(s))
	for _, prefix := range []string{"Telegram Канал ", "Telegram-канал ", "Telegram канал ", "Канал Телеграмм ", "Канал Telegram "} {
		s = strings.TrimPrefix(s, prefix)
	}
	return strings.TrimSpace(s)
}

// parseCount — число подписчиков из «104,267» или «1.4K»; 0, если числа нет.
func parseCount(s string) int {
	s = strings.TrimSpace(s)
	if m := htmlCompact.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
		if err != nil {
			return 0
		}
		if strings.EqualFold(m[2], "M") {
			n *= 1e6
		} else {
			n *= 1e3
		}
		return int(n)
	}
	n, err := strconv.Atoi(htmlDigits.ReplaceAllString(s, ""))
	if err != nil {
		return 0
	}
	return max(n, 0)
}

// cleanHTML — текст без разметки, сущностей и лишних пробелов.
func cleanHTML(s string) string {
	return strings.TrimSpace(htmlSpaces.ReplaceAllString(html.UnescapeString(htmlTag.ReplaceAllString(s, " ")), " "))
}

// cutHTML — то же с обрезкой до разумной длины строки каталога.
func cutHTML(s string) string {
	r := []rune(cleanHTML(s))
	if len(r) > aboutLimit {
		r = append(r[:aboutLimit-1], '…')
	}
	return string(r)
}
