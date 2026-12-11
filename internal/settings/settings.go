// Package settings — настройки приложения: тема, акцент, громкость, кэш,
// учётные данные Telegram API. Хранятся в JSON с правами 0600: в файле
// есть api_hash.
package settings

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"

	"gramofon/internal/jsonfile"
)

// Theme — тема интерфейса.
type Theme string

const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

// Presets — акценты на выбор: оранжевая подпись DESIGN.md первой.
var Presets = []string{"#FA9000", "#FF6B4A", "#34C77B", "#19B8C4", "#3E8BFF", "#8B5CF6", "#FF5CA8"}

// migratedAccent переводит сохранённый жёлтый «Волны» на оранжевую подпись
// DESIGN.md: это был цвет по умолчанию, а не выбор пользователя.
const migratedAccent = "#FFC91A"

type Settings struct {
	Theme           Theme   `json:"theme"`
	Accent          string  `json:"accent"`
	Volume          float64 `json:"volume"`
	Repeat          int     `json:"repeat"`
	Shuffle         bool    `json:"shuffle"`
	CacheLimitMB    int     `json:"cache_limit_mb"`
	Lang            string  `json:"lang"`              // "", "ru" или "en"; пусто — как у системы
	ShelfDrag       bool    `json:"shelf_drag"`        // полки двигаются перетаскиванием, а не колесом
	ShelfDragInvert bool    `json:"shelf_drag_invert"` // обратное направление: как полоса прокрутки
	APIID           int     `json:"api_id,omitempty"`
	APIHash         string  `json:"api_hash,omitempty"`
}

func Default() Settings {
	return Settings{Theme: ThemeSystem, Accent: Presets[0], Volume: 0.8, CacheLimitMB: 2048}
}

// Store — настройки в памяти; каждое изменение сразу попадает в файл.
type Store struct {
	path      string
	mu        sync.Mutex
	s         Settings
	listeners map[int]func(Settings)
	nextID    int
}

// Load читает файл или создаёт каталог с настройками по умолчанию.
func Load(path string) (*Store, error) {
	s := &Store{path: path, s: Default(), listeners: map[int]func(Settings){}}
	err := jsonfile.Read(path, &s.s)
	if errors.Is(err, jsonfile.ErrNoFile) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("настройки %s: %w", path, err)
	}
	if s.s.Accent == migratedAccent {
		s.s.Accent = Presets[0] // жёлтый «Волны» сменился оранжевой подписью
	}
	return s, nil
}

func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.s
}

// Update применяет fn, сохраняет результат и уведомляет подписчиков.
func (s *Store) Update(fn func(*Settings)) Settings {
	s.mu.Lock()
	fn(&s.s)
	current := s.s
	listeners := slices.Collect(maps.Values(s.listeners))
	s.mu.Unlock()

	if err := jsonfile.Write(s.path, current, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "не удалось сохранить настройки:", err)
	}
	for _, fn := range listeners {
		fn(current)
	}
	return current
}

// Subscribe вызывает fn при каждом изменении настроек.
func (s *Store) Subscribe(fn func(Settings)) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextID
	s.nextID++
	s.listeners[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners, id)
	}
}
