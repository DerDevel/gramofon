// Package domain — модель данных плеера: треки, источники, плейлисты.
// Пакет ничего не знает ни о Telegram (gotd), ни об интерфейсе, поэтому
// правила предметной области проверяются здесь обычными юнит-тестами.
package domain

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SourceKind — тип диалога, в котором найдена музыка.
type SourceKind string

const (
	SourceSaved   SourceKind = "saved"   // «Избранное» (Saved Messages)
	SourceChannel SourceKind = "channel" // канал или супергруппа
	SourceChat    SourceKind = "chat"    // обычная группа
	SourceUser    SourceKind = "user"    // личный чат (в том числе с ботом)
)

// Source — диалог, из которого пришла музыка.
type Source struct {
	ID         int64 // «голый» id диалога: у каналов положительный, как в tg.PeerChannel
	Kind       SourceKind
	Title      string
	Username   string // без «@»; только у публичных
	AccessHash int64
}

// Key — стабильный ключ источника для хранения в медиатеке.
func (s Source) Key() string { return string(s.Kind) + ":" + strconv.FormatInt(s.ID, 10) }

// Track — музыкальный файл Telegram.
//
// Треки создаются только шлюзом Telegram после проверки, что документ —
// именно музыка (см. tgapi.musicAttribute), поэтому голосовые сообщения
// в эту модель не попадают в принципе.
type Track struct {
	ID            string // «d<id документа>» — стабильный ключ
	DocID         int64
	AccessHash    int64
	FileReference []byte
	Title         string
	Artist        string
	Album         string
	Duration      time.Duration
	MIME          string
	FileName      string
	Size          int64
	Lossless      bool
	Thumb         string // тип миниатюры обложки («m», «s»…), пусто — обложки нет
	Date          time.Time
	Source        Source
	MessageID     int
}

// NewTrackID возвращает стабильный ключ документа.
func NewTrackID(docID int64) string { return "d" + strconv.FormatInt(docID, 10) }

// DisplayTitle — название, а если его нет — имя файла без расширения.
func (t Track) DisplayTitle() string {
	if t.Title != "" {
		return t.Title
	}
	name := filepath.Base(t.FileName)
	if ext := filepath.Ext(name); len(ext) <= 6 {
		name = strings.TrimSuffix(name, ext)
	}
	if name == "" {
		return "Без названия"
	}
	return name
}

// DisplayArtist — исполнитель, а если не указан — название источника.
func (t Track) DisplayArtist() string {
	if t.Artist != "" {
		return t.Artist
	}
	if t.Source.Title != "" {
		return t.Source.Title
	}
	return "Неизвестный исполнитель"
}

// Ext — безопасное расширение файла: из имени, если оно похоже на расширение,
// иначе — по MIME-типу.
func (t Track) Ext() string {
	ext := strings.ToLower(filepath.Ext(t.FileName))
	if len(ext) >= 2 && len(ext) <= 6 && isASCIIAlnum(ext[1:]) {
		return ext
	}
	return extByMIME(t.MIME)
}

func isASCIIAlnum(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func extByMIME(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/x-flac", "audio/flac":
		return ".flac"
	case "audio/x-wav", "audio/wav", "audio/wave", "audio/vnd.wave":
		return ".wav"
	case "audio/ogg", "application/ogg", "audio/opus":
		return ".ogg"
	case "audio/mp4", "audio/x-m4a", "audio/m4a":
		return ".m4a"
	case "audio/aac", "audio/aacp":
		return ".aac"
	}
	return ".bin"
}

// Playlist — пользовательский плейлист. Хранит только ключи треков:
// метаданные лежат в медиатеке отдельно и не дублируются.
type Playlist struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TrackIDs  []string  `json:"tracks"`
	CreatedAt time.Time `json:"created"`
}

// LikedID — ключ виртуального плейлиста «Любимое».
const LikedID = "liked"
