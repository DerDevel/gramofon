// Package library — медиатека пользователя: «Любимое», плейлисты, недавние
// треки и каналы, добавленные для поиска. Метаданные треков хранятся один
// раз в Tracks, плейлисты держат только ключи — ничего не дублируется.
package library

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"gramofon/internal/domain"
	"gramofon/internal/jsonfile"
)

// Data — снимок медиатеки.
type Data struct {
	Tracks    map[string]domain.Track `json:"tracks"`
	Liked     []string                `json:"liked"`
	Recent    []string                `json:"recent"`
	Playlists []domain.Playlist       `json:"playlists"`
	Sources   []domain.Source         `json:"sources"`
}

type Library struct {
	path      string
	mu        sync.RWMutex
	data      Data
	listeners map[int]func()
	nextID    int

	save saver // относит изменения на диск — в своём потоке
}

const recentLimit = 100

// Open читает файл медиатеки или начинает с пустой.
func Open(path string) (*Library, error) {
	l := &Library{path: path, data: Data{Tracks: map[string]domain.Track{}}, listeners: map[int]func(){}}
	l.save.path, l.save.wake = path, make(chan struct{}, 1)
	err := jsonfile.Read(path, &l.data)
	if errors.Is(err, jsonfile.ErrNoFile) {
		return l, nil
	}
	if err != nil {
		return nil, fmt.Errorf("медиатека %s: %w", path, err)
	}
	if l.data.Tracks == nil {
		l.data.Tracks = map[string]domain.Track{}
	}
	return l, nil
}

// Data возвращает независимую копию: её можно хранить в состоянии интерфейса.
func (l *Library) Data() Data {
	l.mu.RLock()
	defer l.mu.RUnlock()
	data := l.data
	data.Tracks = maps.Clone(l.data.Tracks)
	data.Liked = slices.Clone(l.data.Liked)
	data.Recent = slices.Clone(l.data.Recent)
	data.Playlists = slices.Clone(l.data.Playlists)
	data.Sources = slices.Clone(l.data.Sources)
	return data
}

func (l *Library) IsLiked(id string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return slices.Contains(l.data.Liked, id)
}

// ToggleLike добавляет или убирает трек из «Любимого» и возвращает новое состояние.
func (l *Library) ToggleLike(t domain.Track) bool {
	return l.change(func(d *Data) {
		d.Tracks[t.ID] = t
		if i := slices.Index(d.Liked, t.ID); i >= 0 {
			d.Liked = slices.Delete(d.Liked, i, i+1)
		} else {
			d.Liked = slices.Insert(d.Liked, 0, t.ID) // свежие лайки — в начало списка
		}
	}, func(d *Data) bool { return slices.Contains(d.Liked, t.ID) })
}

// PutTracks запоминает метаданные треков (в том числе обновлённые ссылки на файлы).
func (l *Library) PutTracks(tracks []domain.Track) {
	l.change(func(d *Data) {
		for _, t := range tracks {
			d.Tracks[t.ID] = t
		}
	}, nil)
}

func (l *Library) Track(id string) (domain.Track, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	t, ok := l.data.Tracks[id]
	return t, ok
}

// Tracks возвращает известные треки по ключам, пропуская утраченные.
func (l *Library) Tracks(ids []string) []domain.Track {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]domain.Track, 0, len(ids))
	for _, id := range ids {
		if t, ok := l.data.Tracks[id]; ok {
			out = append(out, t)
		}
	}
	return out
}

// Liked и Recent возвращают треки в порядке добавления и прослушивания.
func (l *Library) Liked() []domain.Track {
	return l.Tracks(list(&l.data, l.mu.RLocker(), func(d *Data) []string { return d.Liked }))
}
func (l *Library) Recent() []domain.Track {
	return l.Tracks(list(&l.data, l.mu.RLocker(), func(d *Data) []string { return d.Recent }))
}
func (l *Library) Sources() []domain.Source {
	return list(&l.data, l.mu.RLocker(), func(d *Data) []domain.Source { return d.Sources })
}

// list возвращает копию среза из данных под блокировкой.
func list[T any](data *Data, lock sync.Locker, get func(*Data) []T) []T {
	lock.Lock()
	defer lock.Unlock()
	return slices.Clone(get(data))
}

// AddRecent ставит трек первым в списке недавних.
func (l *Library) AddRecent(t domain.Track) {
	l.change(func(d *Data) {
		d.Tracks[t.ID] = t
		d.Recent = slices.DeleteFunc(d.Recent, func(id string) bool { return id == t.ID })
		d.Recent = append([]string{t.ID}, d.Recent...)
		if len(d.Recent) > recentLimit {
			d.Recent = d.Recent[:recentLimit]
		}
	}, nil)
}

func (l *Library) CreatePlaylist(name string) domain.Playlist {
	p := domain.Playlist{ID: strconv.FormatInt(time.Now().UnixMilli(), 36), Name: name, CreatedAt: time.Now()}
	l.change(func(d *Data) { d.Playlists = append(d.Playlists, p) }, nil)
	return p
}

func (l *Library) RenamePlaylist(id, name string) {
	l.change(func(d *Data) {
		for i := range d.Playlists {
			if d.Playlists[i].ID == id {
				d.Playlists[i].Name = name
			}
		}
	}, nil)
}

func (l *Library) DeletePlaylist(id string) {
	l.change(func(d *Data) {
		d.Playlists = slices.DeleteFunc(d.Playlists, func(p domain.Playlist) bool { return p.ID == id })
	}, nil)
}

// Playlist возвращает плейлист; для «Любимого» ключи берутся из Liked.
func (l *Library) Playlist(id string) (domain.Playlist, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if id == domain.LikedID {
		return domain.Playlist{ID: id, Name: "Любимое", TrackIDs: slices.Clone(l.data.Liked)}, true
	}
	for _, p := range l.data.Playlists {
		if p.ID == id {
			p.TrackIDs = slices.Clone(p.TrackIDs)
			return p, true
		}
	}
	return domain.Playlist{}, false
}

// AddToPlaylist добавляет треки в конец плейлиста без повторов.
func (l *Library) AddToPlaylist(id string, tracks []domain.Track) {
	l.change(func(d *Data) {
		for _, t := range tracks {
			d.Tracks[t.ID] = t
		}
		if id == domain.LikedID {
			// Свежие лайки — в начало: «Любимое» читается от последних
			// добавленных к первым.
			var fresh []string
			for _, t := range tracks {
				if !slices.Contains(d.Liked, t.ID) {
					fresh = append(fresh, t.ID)
				}
			}
			d.Liked = slices.Insert(d.Liked, 0, fresh...)
			return
		}
		for i := range d.Playlists {
			if d.Playlists[i].ID != id {
				continue
			}
			for _, t := range tracks {
				if !slices.Contains(d.Playlists[i].TrackIDs, t.ID) {
					d.Playlists[i].TrackIDs = append(d.Playlists[i].TrackIDs, t.ID)
				}
			}
		}
	}, nil)
}

// RemoveFromPlaylist убирает трек из плейлиста (метаданные трека остаются).
func (l *Library) RemoveFromPlaylist(id, trackID string) {
	l.change(func(d *Data) {
		if id == domain.LikedID {
			d.Liked = slices.DeleteFunc(d.Liked, func(s string) bool { return s == trackID })
			return
		}
		for i := range d.Playlists {
			if d.Playlists[i].ID == id {
				d.Playlists[i].TrackIDs = slices.DeleteFunc(d.Playlists[i].TrackIDs, func(s string) bool { return s == trackID })
			}
		}
	}, nil)
}

// AddSource добавляет канал для поиска; повторно добавленный обновляется.
func (l *Library) AddSource(s domain.Source) {
	l.change(func(d *Data) {
		for i := range d.Sources {
			if d.Sources[i].Key() == s.Key() {
				d.Sources[i] = s
				return
			}
		}
		d.Sources = append(d.Sources, s)
	}, nil)
}

func (l *Library) RemoveSource(s domain.Source) {
	l.change(func(d *Data) {
		d.Sources = slices.DeleteFunc(d.Sources, func(x domain.Source) bool { return x.Key() == s.Key() })
	}, nil)
}

// change применяет редактирование, готовит данные для сохранения и уведомляет
// подписчиков. Сама запись на диск идёт в потоке писателя (saver): вызов
// приходит из потока интерфейса, и ожидание диска — с fsync и файлом,
// растущим с медиатекой, — останавливало бы окно на каждом изменении.
func (l *Library) change(edit func(*Data), result func(*Data) bool) bool {
	l.mu.Lock()
	edit(&l.data)
	var ret bool
	if result != nil {
		ret = result(&l.data)
	}
	listeners := slices.Collect(maps.Values(l.listeners))
	data, err := jsonfile.Marshal(l.data) // под замком: Marshal читает те же данные
	l.mu.Unlock()

	if err != nil {
		fmt.Fprintln(os.Stderr, "не удалось сохранить медиатеку:", err)
	} else {
		l.save.enqueue(data)
	}
	for _, fn := range listeners {
		fn()
	}
	return ret
}

// Flush ждёт, пока на диске не окажется всё, что изменили до вызова, — так
// приложение ничего не теряет на выходе.
func (l *Library) Flush() { l.save.flush() }

// saver пишет изменения на диск в своём потоке. Пока пишется одна порция,
// следующая не копится: её заменяет более новая, и на диске всегда оказывается
// последнее состояние.
type saver struct {
	path string
	wake chan struct{} // будит писателя

	mu   sync.Mutex
	data []byte        // что ожидает записи
	idle chan struct{} // закрывается, когда ожидать нечего; nil — писать нечего
	once sync.Once
}

func (s *saver) enqueue(data []byte) {
	s.mu.Lock()
	s.data = data
	if s.idle == nil {
		s.idle = make(chan struct{})
	}
	s.mu.Unlock()
	s.once.Do(func() { go s.loop() })
	select {
	case s.wake <- struct{}{}:
	default: // писатель ещё не проснулся — будить повторно не нужно
	}
}

// loop пишет порции, пока они приходят; когда очередь пуста, закрывает idle.
// Лишний сигнал будения не редкость: изменения приходят, пока писатель занят
// первой порцией, — с пустой очередью ему просто нечего делать.
func (s *saver) loop() {
	for range s.wake {
		for {
			s.mu.Lock()
			if s.data == nil {
				if s.idle != nil {
					close(s.idle)
					s.idle = nil
				}
				s.mu.Unlock()
				break
			}
			data := s.data
			s.data = nil
			s.mu.Unlock()
			if err := jsonfile.WriteBytes(s.path, data, 0o600); err != nil {
				fmt.Fprintln(os.Stderr, "не удалось сохранить медиатеку:", err)
			}
		}
	}
}

// flush ждёт конца записи: idle закрыт ровно тогда, когда очередь пуста и
// ничего не пишется.
func (s *saver) flush() {
	s.mu.Lock()
	idle := s.idle
	s.mu.Unlock()
	if idle != nil {
		<-idle
	}
}

// Subscribe вызывает fn после каждого изменения.
func (l *Library) Subscribe(fn func()) (cancel func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := l.nextID
	l.nextID++
	l.listeners[id] = fn
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.listeners, id)
	}
}
