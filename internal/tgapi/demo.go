package tgapi

import (
	"bufio"
	"context"
	"encoding/binary"
	"image"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"rsc.io/qr"

	"gramofon/internal/domain"
	"gramofon/internal/query"
)

// Demo — шлюз без сети: вымышленные треки и синтезированный звук. Позволяет
// посмотреть интерфейс и проверить плеер, пока нет api_id.
type Demo struct{}

// NewDemo создаёт демо-шлюз.
func NewDemo() *Demo { return &Demo{} }

var demoSources = []domain.Source{
	{Kind: domain.SourceSaved, Title: "Избранное"},
	{ID: 101, Kind: domain.SourceChannel, Title: "Инди-волна", Username: "indie_wave", AccessHash: 1},
	{ID: 102, Kind: domain.SourceChannel, Title: "Электроника", Username: "electro_daily", AccessHash: 2},
	{ID: 103, Kind: domain.SourceChannel, Title: "Джаз-клуб", Username: "jazzclub", AccessHash: 3},
	{ID: 104, Kind: domain.SourceChannel, Title: "Рок-архив", Username: "rock_archive", AccessHash: 4},
	{ID: 201, Kind: domain.SourceUser, Title: "Аня", AccessHash: 5},
}

// demoLibrary — вымышленные треки по ключам; порядок в demoOrder — для «Главной».
var (
	demoLibrary = buildDemoLibrary()
	demoOrder   = sortedKeys(demoLibrary)
)

// buildDemoLibrary: источник, название, исполнитель, секунды, lossless.
func buildDemoLibrary() map[string]domain.Track {
	rows := []struct {
		src           int
		title, artist string
		seconds       int
		lossless      bool
	}{
		{2, "Северный свет", "Полярные Огни", 68, false},
		{2, "Тише", "Полярные Огни", 54, false},
		{1, "Волна", "Месяц Сентябрь", 72, true},
		{1, "Летящие камни", "Месяц Сентябрь", 61, false},
		{3, "Синий час", "Квартет Люмир", 80, false},
		{3, "Последний трамвай", "Квартет Люмир", 66, true},
		{4, "Кино и вино", "Старый Магнитофон", 58, false},
		{4, "Дым", "Старый Магнитофон", 63, false},
		{2, "Метро", "Полярные Огни", 47, false},
		{1, "Стекло", "Месяц Сентябрь", 70, false},
		{5, "Утренний плейлист", "Аня", 52, false},
		{3, "Минор", "Квартет Люмир", 75, false},
		{4, "Шоссе", "Старый Магнитофон", 69, true},
		{1, "Комета", "Месяц Сентябрь", 64, false},
		{2, "Полночь", "Полярные Огни", 57, false},
		{0, "Любимая", "Кто-то", 49, false},
	}
	lib := make(map[string]domain.Track, len(rows))
	for i, r := range rows {
		docID := int64(1000 + i)
		ext := map[bool]string{true: ".flac", false: ".mp3"}[r.lossless]
		lib[domain.NewTrackID(docID)] = domain.Track{
			ID: domain.NewTrackID(docID), DocID: docID, AccessHash: int64(i + 1),
			FileReference: []byte("demo"), Title: r.title, Artist: r.artist,
			Duration: time.Duration(r.seconds) * time.Second, MIME: "audio/mpeg", FileName: r.title + ext,
			Size: int64(r.seconds) * 16000, Lossless: r.lossless, Date: time.Unix(int64(1_700_000_000+i*86400), 0).UTC(),
			Source: demoSources[r.src], MessageID: i + 1,
		}
	}
	return lib
}

func sortedKeys(m map[string]domain.Track) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Tracks возвращает все демо-треки — для «Главной».
func (d *Demo) Tracks() []domain.Track {
	out := make([]domain.Track, 0, len(demoOrder))
	for _, id := range demoOrder {
		out = append(out, demoLibrary[id])
	}
	return out
}

func (d *Demo) Self(context.Context) (string, error) { return "Демо", nil }
func (d *Demo) Close() error                         { return nil }

func (d *Demo) SendCode(context.Context, string) (CodeInfo, error) { return CodeInfo{}, ErrDemo }

func (d *Demo) ResendCode(context.Context, string, string) (CodeInfo, error) {
	return CodeInfo{}, ErrDemo
}

// LoginQR показывает код, неотличимый от настоящего: отсканировать его нельзя,
// ожидание длится, пока пользователь не уйдёт назад.
func (d *Demo) LoginQR(ctx context.Context, show func(image.Image) error) error {
	code, err := qr.Encode("tg://login?token=ZGVtbw", qr.M)
	if err != nil {
		return err
	}
	if err := show(qrPicture(code)); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}
func (d *Demo) SignIn(context.Context, string, string, string) error {
	return ErrDemo
}
func (d *Demo) Password(context.Context, string) error { return ErrDemo }
func (d *Demo) LogOut(context.Context) error           { return nil }

func (d *Demo) Avatar(context.Context) ([]byte, error) { return nil, ErrNoAvatar }

func (d *Demo) Dialogs(context.Context) ([]domain.Source, error) {
	return slices.Clone(demoSources), nil
}

func (d *Demo) Resolve(_ context.Context, username string) (domain.Source, error) {
	username = strings.TrimPrefix(strings.ToLower(username), "@")
	for _, s := range demoSources {
		if s.Username == username {
			return s, nil
		}
	}
	return domain.Source{}, ErrNotFound
}

func (d *Demo) SearchGlobal(_ context.Context, q string, limit int) ([]domain.Track, error) {
	return d.search(q, nil, limit), nil
}

func (d *Demo) SearchIn(_ context.Context, src domain.Source, q string, limit int) ([]domain.Track, error) {
	key := src.Key()
	return d.search(q, &key, limit), nil
}

// MusicPage отдаёт музыку демо-источника одной страницей.
func (d *Demo) MusicPage(_ context.Context, src domain.Source, offsetID, limit int) ([]domain.Track, int, error) {
	if offsetID > 0 {
		return nil, 0, nil
	}
	key := src.Key()
	return d.search("", &key, limit), 0, nil
}

// Catalog в демо — те же вымышленные каналы.
func (d *Demo) Catalog(context.Context, []domain.Source) ([]domain.Source, error) {
	var out []domain.Source
	for _, s := range demoSources {
		if s.Kind == domain.SourceChannel {
			out = append(out, s)
		}
	}
	return out, nil
}

func (d *Demo) search(q string, srcKey *string, limit int) []domain.Track {
	tokens := query.Tokens(q)
	var out []domain.Track
	for _, id := range demoOrder {
		t := demoLibrary[id]
		if srcKey != nil && t.Source.Key() != *srcKey {
			continue
		}
		if len(tokens) == 0 || query.Match(tokens, []string{t.Title, t.Artist}) > 0 {
			out = append(out, t)
		}
	}
	return out[:min(len(out), limit)]
}

// Fetch пишет синтезированный WAV: у каждого трека своя тональность.
func (d *Demo) Fetch(_ context.Context, t domain.Track, dst io.WriterAt) error {
	w := bufio.NewWriterSize(&sequential{dst: dst}, 1<<16)
	writeErr := writeDemoWAV(w, int(t.Duration.Seconds()), t.DocID)
	if err := w.Flush(); writeErr == nil {
		writeErr = err
	}
	return writeErr
}

// sequential пишет в dst подряд, с начала файла: демо-файл не качают по частям.
type sequential struct {
	dst io.WriterAt
	off int64
}

func (s *sequential) Write(p []byte) (int, error) {
	n, err := s.dst.WriteAt(p, s.off)
	s.off += int64(n)
	return n, err
}

func (d *Demo) Thumb(context.Context, domain.Track) ([]byte, error) { return nil, ErrNoThumb }

// SaveMusic в демо-режиме ничего не транслирует.
func (d *Demo) SaveMusic(context.Context, domain.Track) error { return nil }

// Forward в демо-режиме всегда удаётся: интерфейс показать можно и без сети.
func (d *Demo) Forward(context.Context, domain.Track) error { return nil }

// ReportListen в демо-режиме ничего не транслирует.
func (d *Demo) ReportListen(context.Context, domain.Track, int) error { return nil }

// writeDemoWAV пишет моно-WAV 22,05 кГц: прогрессия из четырёх аккордов с
// затуханием, пульсирующий бас и щелчок в начале такта — по нему слышен ритм.
func writeDemoWAV(w *bufio.Writer, seconds int, seed int64) error {
	const rate = 22050
	frames := seconds * rate
	var head [44]byte
	copy(head[0:], "RIFF")
	binary.LittleEndian.PutUint32(head[4:], uint32(36+frames*2))
	copy(head[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(head[16:], 16)
	binary.LittleEndian.PutUint16(head[20:], 1) // PCM
	binary.LittleEndian.PutUint16(head[22:], 1) // моно
	binary.LittleEndian.PutUint32(head[24:], rate)
	binary.LittleEndian.PutUint32(head[28:], rate*2)
	binary.LittleEndian.PutUint16(head[32:], 2)
	binary.LittleEndian.PutUint16(head[34:], 16)
	copy(head[36:], "data")
	binary.LittleEndian.PutUint32(head[40:], uint32(frames*2))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}

	chords := [][]float64{{261.63, 329.63, 392}, {220, 261.63, 329.63}, {174.61, 220, 261.63}, {196, 246.94, 293.66}}
	shift := math.Pow(2, float64(seed%7)/12) // транспонирование
	var sample [2]byte
	for i := range frames {
		t := float64(i) / rate
		chord := chords[int(t/2)%len(chords)]
		bar := math.Mod(t, 2)
		v := 0.0
		for k, f := range chord {
			v += 0.22 * math.Exp(-2.5*bar) * math.Sin(2*math.Pi*f*shift*t+float64(k))
		}
		v += 0.25 * math.Exp(-6*math.Mod(t, 0.5)) * math.Sin(2*math.Pi*chord[0]/2*shift*t)
		v += 0.3 * math.Exp(-60*bar) * math.Sin(2*math.Pi*2400*t)
		binary.LittleEndian.PutUint16(sample[:], uint16(int16(max(-1, min(v, 1))*32000)))
		if _, err := w.Write(sample[:]); err != nil {
			return err
		}
	}
	return nil
}
