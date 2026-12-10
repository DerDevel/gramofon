package tgapi

import (
	"context"
	"sort"
	"strings"

	"github.com/gotd/td/tg"

	"gramofon/internal/domain"
)

// Поиск по названию трека сервер не делает (см. SearchIn), поэтому «по всему
// Telegram» ищет локальный индекс музыки. Его наполняет каталог публичных
// музыкальных каналов, который приложение подбирает само: поиск каналов по
// ключевым словам и «похожие каналы» из подписок пользователя.

// catalogQueries — запросы к поиску каналов.
var catalogQueries = []string{"музыка", "music", "песни", "muzika", "треки"}

// musicWords — по ним канал признаётся музыкальным: в «похожих» попадаются
// каналы совсем другой тематики.
var musicWords = []string{"музык", "песн", "трек", "music", "muzik", "song", "audio", "mp3", "flac", "playlist"}

// catalogSize — сколько каналов входит в каталог.
const catalogSize = 30

// Catalog возвращает публичные музыкальные каналы — самые крупные по числу
// подписчиков. seeds — каналы пользователя: для них запрашиваются «похожие»,
// так каталог подстраивается под вкусы. Ошибка — только если не нашлось
// ни одного канала.
func (t *Telegram) Catalog(ctx context.Context, seeds []domain.Source) ([]domain.Source, error) {
	type entry struct {
		src     domain.Source
		members int
	}
	found := map[int64]entry{}
	add := func(c tg.ChatClass) (entry, bool) {
		ch, ok := c.(*tg.Channel)
		if !ok || ch.Megagroup || ch.Username == "" || !isMusicTitle(ch.Title) {
			return entry{}, false
		}
		e := entry{domain.Source{
			ID: ch.ID, Kind: domain.SourceChannel, Title: ch.Title, Username: ch.Username, AccessHash: ch.AccessHash,
		}, ch.ParticipantsCount}
		found[ch.ID] = e
		return e, true
	}
	similar := func(src domain.Source) {
		if src.Kind != domain.SourceChannel || src.AccessHash == 0 {
			return
		}
		res, err := t.api.ChannelsGetChannelRecommendations(ctx, &tg.ChannelsGetChannelRecommendationsRequest{
			Channel: &tg.InputChannel{ChannelID: src.ID, AccessHash: src.AccessHash},
		})
		if err != nil {
			return
		}
		switch res := res.(type) {
		case *tg.MessagesChats:
			for _, c := range res.Chats {
				add(c)
			}
		case *tg.MessagesChatsSlice:
			for _, c := range res.Chats {
				add(c)
			}
		}
	}

	for _, q := range catalogQueries {
		if res, err := t.api.ContactsSearch(ctx, &tg.ContactsSearchRequest{Q: q, Limit: 30, Broadcasts: true}); err == nil {
			for _, c := range res.Chats {
				add(c)
			}
		}
	}
	// «Похожие» берутся у музыкальных каналов пользователя и у крупнейших
	// из найденных: у музыкального канала они почти всегда по той же теме.
	var top []entry
	for _, e := range found {
		top = append(top, e)
	}
	sort.Slice(top, func(i, j int) bool { return top[i].members > top[j].members })
	for _, s := range seeds {
		if isMusicTitle(s.Title) {
			similar(s)
		}
	}
	for i, e := range top {
		if i < 5 {
			similar(e.src)
		}
	}

	out := make([]entry, 0, len(found))
	for _, e := range found {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].members > out[j].members })
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	catalog := make([]domain.Source, 0, min(len(out), catalogSize))
	for _, e := range out[:min(len(out), catalogSize)] {
		catalog = append(catalog, e.src)
	}
	return catalog, nil
}

// isMusicTitle — в названии канала есть музыкальное слово.
func isMusicTitle(title string) bool {
	title = strings.ToLower(title)
	for _, w := range musicWords {
		if strings.Contains(title, w) {
			return true
		}
	}
	return false
}
