// Package desktop связывает плеер с рабочим столом: системная тема, launcher
// со значком и, на Linux, управление воспроизведением из среды (MPRIS).
package desktop

import (
	"time"

	"gramofon/internal/domain"
	"gramofon/internal/player"
)

// Scheme — тема, которую предпочитает система.
type Scheme int8

const (
	NoPreference Scheme = iota // системе всё равно или определить не удалось
	PreferDark
	PreferLight
)

func (s Scheme) String() string {
	return [...]string{"нет предпочтений", "тёмная", "светлая"}[s]
}

// Имя и путь плеера на шине сеанса: по ним внешние команды (комбинации
// клавиш ОС) находят запущенный плеер.
const (
	MediaName = "org.mpris.MediaPlayer2.gramofon"
	MediaPath = "/org/mpris/MediaPlayer2"
)

// MediaSource — что системному медиа-виджету нужно от плеера. Методы
// вызываются не из потока интерфейса, поэтому должны быть потокобезопасны.
type MediaSource interface {
	Status() player.Status
	Subscribe(func(player.Status)) (cancel func())
	Toggle()
	Next()
	Prev()
	Seek(time.Duration)
	SetRepeat(player.Repeat)
	SetShuffle(bool)
	SetVolume(float64)
	Art(domain.Track) string // URL файла обложки или ""
}
