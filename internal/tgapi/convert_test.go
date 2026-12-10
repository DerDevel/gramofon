package tgapi

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"gramofon/internal/domain"
)

func doc(attrs ...tg.DocumentAttributeClass) *tg.Document {
	return &tg.Document{ID: 42, AccessHash: 7, FileReference: []byte("ref"), MimeType: "audio/mpeg", Size: 12345, Attributes: attrs}
}

// Голосовые сообщения не должны попадать в плеер ни при каких условиях.
func TestVoiceNeverPasses(t *testing.T) {
	music := &tg.DocumentAttributeAudio{Duration: 240, Title: "Песня", Performer: "Группа"}
	voice := &tg.DocumentAttributeAudio{Voice: true, Duration: 30}
	cases := map[string]*tg.Document{
		"музыка":            doc(music, &tg.DocumentAttributeFilename{FileName: "song.mp3"}),
		"голосовое":         doc(voice),
		"видеосообщение":    doc(&tg.DocumentAttributeVideo{RoundMessage: true}, voice),
		"гифка со звуком":   doc(&tg.DocumentAttributeVideo{}, &tg.DocumentAttributeAnimated{}, music),
		"видео со звуком":   doc(&tg.DocumentAttributeVideo{}, music),
		"стикер":            doc(&tg.DocumentAttributeSticker{}, &tg.DocumentAttributeVideo{}),
		"файл без атрибута": doc(&tg.DocumentAttributeFilename{FileName: "song.mp3"}),
		"ничего":            nil,
	}
	for name, d := range cases {
		_, ok := musicAttribute(d)
		if want := name == "музыка"; ok != want {
			t.Errorf("%s: пропущен=%v, ожидалось %v", name, ok, want)
		}
	}
}

func TestTracksFromMessages(t *testing.T) {
	anya := &tg.User{ID: 5, AccessHash: 50, FirstName: "Аня"}
	channel := &tg.Channel{ID: 9, AccessHash: 90, Title: "Музыка", Username: "music"}
	chat := &tg.Chat{ID: 3, Title: "Группа"}
	p := newPeers([]tg.UserClass{anya}, []tg.ChatClass{channel, chat})

	music := doc(&tg.DocumentAttributeAudio{Duration: 200, Title: "Волна", Performer: "Кино"},
		&tg.DocumentAttributeFilename{FileName: "volna.mp3"})
	music.ID = 1
	music.Thumbs = []tg.PhotoSizeClass{&tg.PhotoSize{Type: "s"}, &tg.PhotoSize{Type: "x"}, &tg.PhotoSize{Type: "m"}}
	music.Date = 1
	voiceMsg := &tg.Message{ID: 11, PeerID: &tg.PeerChannel{ChannelID: 9}, Date: 2,
		Media: &tg.MessageMediaDocument{Document: doc(&tg.DocumentAttributeAudio{Voice: true})}}
	messages := []tg.MessageClass{
		&tg.Message{ID: 10, PeerID: &tg.PeerChannel{ChannelID: 9}, Date: 1700000000, Media: &tg.MessageMediaDocument{Document: music}},
		voiceMsg,
		&tg.Message{ID: 12, PeerID: &tg.PeerUser{UserID: 5}, Date: 3, Media: &tg.MessageMediaDocument{Document: func() *tg.Document {
			d := doc(&tg.DocumentAttributeAudio{Duration: 100, Title: "Без обложки"})
			d.ID = 2
			return d
		}()}},
		&tg.MessageService{},
		&tg.MessageEmpty{},
		&tg.Message{ID: 13, PeerID: &tg.PeerChat{ChatID: 3}, Media: &tg.MessageMediaPhoto{}},
		&tg.Message{ID: 14, PeerID: &tg.PeerChannel{ChannelID: 77}, Date: 4, Media: &tg.MessageMediaDocument{Document: func() *tg.Document {
			d := doc(&tg.DocumentAttributeAudio{Duration: 100, Title: "Неизвестный диалог"})
			d.ID = 3
			return d
		}()}},
	}
	fallback := domain.Source{Title: "Поиск по Telegram"}
	got := tracksFromMessages(messages, p, func(peer tg.PeerClass) domain.Source {
		if s, ok := p.source(peer); ok {
			return s
		}
		return fallback
	})
	if len(got) != 3 {
		t.Fatalf("%d треков, ожидалось 3 (голосовое, служебное и пустое пропускаются)", len(got))
	}
	first := got[0]
	if first.ID != "d1" || first.Title != "Волна" || first.Artist != "Кино" || first.Duration != 200*time.Second ||
		first.FileName != "volna.mp3" || first.Thumb != "m" || first.MessageID != 10 || first.AccessHash != 7 ||
		string(first.FileReference) != "ref" || first.Ext() != ".mp3" {
		t.Errorf("первый трек %+v", first)
	}
	if s := first.Source; s.Kind != domain.SourceChannel || s.Title != "Музыка" || s.Username != "music" || s.AccessHash != 90 {
		t.Errorf("источник-канал %+v", s)
	}
	if s := got[1].Source; s.Kind != domain.SourceUser || s.Title != "Аня" || s.AccessHash != 50 {
		t.Errorf("источник-пользователь %+v", s)
	}
	if got[1].Thumb != "" {
		t.Errorf("без миниатюр Thumb должен быть пустым, получили %q", got[1].Thumb)
	}
	if s := got[2].Source; s.Title != "Поиск по Telegram" {
		t.Errorf("нерасшифрованный диалог должен получать fallback, получили %+v", s)
	}
}

func TestThumbTypeAndLossless(t *testing.T) {
	thumbs := func(types ...string) []tg.PhotoSizeClass {
		out := make([]tg.PhotoSizeClass, len(types))
		for i, s := range types {
			if i%2 == 0 {
				out[i] = &tg.PhotoSize{Type: s}
			} else {
				out[i] = &tg.PhotoSizeProgressive{Type: s}
			}
		}
		return out
	}
	for th, want := range map[string]string{
		"m": "m", "b": "b", "x": "x", "s": "s", "y": "y", "a": "",
	} {
		if got := thumbType(thumbs(th)); got != want {
			t.Errorf("thumbType(%s) = %q, want %q", th, got, want)
		}
	}
	if got := thumbType(thumbs("y", "s", "x", "m")); got != "m" {
		t.Errorf("предпочтение %q, ожидалось m", got)
	}
	if !isLossless("audio/x-flac", "x.mp3") || !isLossless("audio/mpeg", "X.WAV") || isLossless("audio/mpeg", "x.mp3") {
		t.Error("isLossless")
	}
}

func TestInputPeer(t *testing.T) {
	src := domain.Source{ID: 9, AccessHash: 90}
	src.Kind = domain.SourceSaved
	if _, ok := inputPeer(src).(*tg.InputPeerSelf); !ok {
		t.Error("saved → InputPeerSelf")
	}
	src.Kind = domain.SourceChannel
	if p, ok := inputPeer(src).(*tg.InputPeerChannel); !ok || p.ChannelID != 9 || p.AccessHash != 90 {
		t.Error("channel → InputPeerChannel")
	}
	src.Kind = domain.SourceChat
	if p, ok := inputPeer(src).(*tg.InputPeerChat); !ok || p.ChatID != 9 {
		t.Error("chat → InputPeerChat")
	}
	src.Kind = domain.SourceUser
	if p, ok := inputPeer(src).(*tg.InputPeerUser); !ok || p.UserID != 9 || p.AccessHash != 90 {
		t.Error("user → InputPeerUser")
	}
}

func TestDemo(t *testing.T) {
	d := NewDemo()
	all := d.Tracks()
	if len(all) == 0 {
		t.Fatal("демо-треки отсутствуют")
	}
	ctx := context.Background()
	got, _ := d.SearchGlobal(ctx, "волна", 100)
	if len(got) != 1 || got[0].Title != "Волна" {
		t.Errorf("глобальный поиск: %+v", got)
	}
	in, _ := d.SearchIn(ctx, demoSources[1], "", 100)
	if len(in) == 0 || slices.ContainsFunc(in, func(x domain.Track) bool { return x.Source.ID != 101 }) {
		t.Errorf("поиск по источнику вернул чужие треки: %d", len(in))
	}
	if src, err := d.Resolve(ctx, "@jazzclub"); err != nil || src.Title != "Джаз-клуб" {
		t.Errorf("Resolve: %+v %v", src, err)
	}
	if _, err := d.Resolve(ctx, "нет-такого"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resolve несуществующего: %v", err)
	}
	if _, err := d.SendCode(ctx, "+79990000000"); !errors.Is(err, ErrDemo) {
		t.Errorf("в демо вход должен быть недоступен: %v", err)
	}

	// Демо-файл пишется по частям на свои места — как настоящий из Telegram.
	var out memFile
	if err := d.Fetch(ctx, all[0], &out); err != nil {
		t.Fatal(err)
	}
	if len(out.data) < 44+22050*2*10 {
		t.Errorf("демо-файл %d байт: слишком короткий", len(out.data))
	}
}

// memFile — файл в памяти: пишется по смещению, как файл на диске.
type memFile struct{ data []byte }

func (m *memFile) WriteAt(p []byte, off int64) (int, error) {
	if end := off + int64(len(p)); end > int64(len(m.data)) {
		m.data = append(m.data, make([]byte, end-int64(len(m.data)))...)
	}
	return copy(m.data[off:], p), nil
}
