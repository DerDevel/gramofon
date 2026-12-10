package tgapi

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/gotd/td/tg"

	"gramofon/internal/domain"
)

// musicAttribute проверяет документ и возвращает его аудиоатрибут, если
// документ — музыка.
//
// Единственное место, где решается, что попадает в плеер. Отсекаются:
//   - голосовые сообщения (Voice) и видеосообщения — по атрибуту Voice или Video;
//   - стикеры, гифки и видеофайлы — даже если у них есть звук;
//   - документы без аудиоатрибута: Telegram показывает их файлами, а не музыкой,
//     и неизвестно, звук ли это вообще.
//
// Фильтр InputMessagesFilterMusic на сервере делает то же самое, но полагаться
// только на сервер нельзя: проверка на клиенте — вторая линия защиты.
func musicAttribute(doc *tg.Document) (*tg.DocumentAttributeAudio, bool) {
	if doc == nil {
		return nil, false
	}
	var audio *tg.DocumentAttributeAudio
	for _, attr := range doc.Attributes {
		switch a := attr.(type) {
		case *tg.DocumentAttributeAudio:
			audio = a
		case *tg.DocumentAttributeVideo, *tg.DocumentAttributeSticker, *tg.DocumentAttributeAnimated:
			return nil, false
		}
	}
	if audio == nil || audio.Voice {
		return nil, false
	}
	return audio, true
}

// tracksFromMessages собирает треки из ответа с сообщениями. fallback —
// источник для сообщений, чей диалог не расшифрован в ответе.
func tracksFromMessages(messages []tg.MessageClass, p *peers, fallback func(tg.PeerClass) domain.Source) []domain.Track {
	var out []domain.Track
	for _, class := range messages {
		m, ok := class.(*tg.Message)
		if !ok { // служебные сообщения и пропущенные
			continue
		}
		media, ok := m.Media.(*tg.MessageMediaDocument)
		if !ok {
			continue
		}
		doc, ok := media.Document.(*tg.Document)
		if !ok {
			continue
		}
		attr, ok := musicAttribute(doc)
		if !ok {
			continue
		}
		name := fileName(doc.Attributes)
		out = append(out, domain.Track{
			ID:            domain.NewTrackID(doc.ID),
			DocID:         doc.ID,
			AccessHash:    doc.AccessHash,
			FileReference: slices.Clone(doc.FileReference),
			Title:         attr.Title,
			Artist:        attr.Performer,
			Duration:      time.Duration(attr.Duration) * time.Second,
			MIME:          doc.MimeType,
			FileName:      name,
			Size:          doc.Size,
			Lossless:      isLossless(doc.MimeType, name),
			Thumb:         thumbType(doc.Thumbs),
			Date:          time.Unix(int64(m.Date), 0).UTC(),
			Source:        fallback(m.PeerID),
			MessageID:     m.ID,
		})
	}
	return out
}

func fileName(attrs []tg.DocumentAttributeClass) string {
	for _, attr := range attrs {
		if f, ok := attr.(*tg.DocumentAttributeFilename); ok {
			return f.FileName
		}
	}
	return ""
}

func isLossless(mime, name string) bool {
	return mime == "audio/x-flac" || mime == "audio/flac" || mime == "audio/x-wav" ||
		mime == "audio/wav" || strings.HasSuffix(strings.ToLower(name), ".flac") || strings.HasSuffix(strings.ToLower(name), ".wav")
}

// thumbType выбирает миниатюру обложки: 320 px хватает, большие — лишний трафик.
func thumbType(thumbs []tg.PhotoSizeClass) string {
	var have []string
	for _, th := range thumbs {
		switch th := th.(type) {
		case *tg.PhotoSize:
			have = append(have, th.Type)
		case *tg.PhotoSizeProgressive:
			have = append(have, th.Type)
		}
	}
	for _, want := range []string{"m", "b", "x", "s", "y"} {
		if slices.Contains(have, want) {
			return want
		}
	}
	return ""
}

// peers расшифровывает id диалогов в названия и access_hash по спискам
// users и chats, которые Telegram прикладывает к ответам с сообщениями.
type peers struct {
	users    map[int64]*tg.User
	chats    map[int64]*tg.Chat
	channels map[int64]*tg.Channel
}

func newPeers(users []tg.UserClass, chats []tg.ChatClass) *peers {
	p := &peers{
		users:    make(map[int64]*tg.User, len(users)),
		chats:    make(map[int64]*tg.Chat, len(chats)),
		channels: make(map[int64]*tg.Channel, len(chats)),
	}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok {
			p.users[user.ID] = user
		}
	}
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			p.chats[c.ID] = c
		case *tg.Channel:
			p.channels[c.ID] = c
		}
	}
	return p
}

func (p *peers) source(peer tg.PeerClass) (domain.Source, bool) {
	switch peer := peer.(type) {
	case *tg.PeerUser:
		if u, ok := p.users[peer.UserID]; ok {
			return domain.Source{ID: u.ID, Kind: domain.SourceUser, Title: displayName(u), Username: u.Username, AccessHash: u.AccessHash}, true
		}
	case *tg.PeerChat:
		if c, ok := p.chats[peer.ChatID]; ok {
			return domain.Source{ID: c.ID, Kind: domain.SourceChat, Title: c.Title}, true
		}
	case *tg.PeerChannel:
		if c, ok := p.channels[peer.ChannelID]; ok {
			return domain.Source{ID: c.ID, Kind: domain.SourceChannel, Title: c.Title, Username: c.Username, AccessHash: c.AccessHash}, true
		}
	}
	return domain.Source{}, false
}

// input строит адрес диалога для запросов к Telegram по peer из ответа.
func (p *peers) input(peer tg.PeerClass) (tg.InputPeerClass, bool) {
	s, ok := p.source(peer)
	if !ok {
		return nil, false
	}
	return inputPeer(s), true
}

// inputPeer строит адрес диалога для запросов к Telegram.
func inputPeer(s domain.Source) tg.InputPeerClass {
	switch s.Kind {
	case domain.SourceSaved:
		return &tg.InputPeerSelf{}
	case domain.SourceChannel:
		return &tg.InputPeerChannel{ChannelID: s.ID, AccessHash: s.AccessHash}
	case domain.SourceChat:
		return &tg.InputPeerChat{ChatID: s.ID}
	default:
		return &tg.InputPeerUser{UserID: s.ID, AccessHash: s.AccessHash}
	}
}

// displayName — имя, которое видно на экране. Декоративные символы (мягкий
// перенос, невидимые пробелы) убираются: иначе имя выглядит пустым. Если
// видимого имени нет — имя пользователя, затем телефон.
func displayName(u *tg.User) string {
	clean := func(s string) string {
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) || (unicode.Is(unicode.Zs, r) && r != ' ') {
				return -1
			}
			return r
		}, s))
	}
	if name := clean(u.FirstName + " " + u.LastName); name != "" {
		return name
	}
	for _, name := range append([]tg.Username{{Username: u.Username, Active: true}}, u.Usernames...) {
		if name.Active && name.Username != "" {
			return "@" + name.Username
		}
	}
	if u.Phone != "" {
		return "+" + u.Phone
	}
	return "Пользователь"
}
