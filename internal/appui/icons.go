package appui

import (
	"fmt"
	"strings"

	"github.com/golang-gui/goui/icon/svg"
)

// icons — монохромные значки на сетке 24 DIP (lucide). Цвет задаёт стиль
// Icon, поэтому в контуре всегда чёрный.
type icons struct {
	play, pause, previous, next        *svg.Source
	heart, heartFilled                 *svg.Source
	shuffle, repeat, repeatOne         *svg.Source
	volume, search, queue              *svg.Source
	home, library, sun, moon, settings *svg.Source
	plus, clock, close, check, more    *svg.Source
	trash, at, logout, user            *svg.Source
	note, playNext, playlistAdd        *svg.Source
	back, alert, mic                   *svg.Source
	sparkle, radio, send, download     *svg.Source
	compass                            *svg.Source
}

func stroke(d string) string {
	return `<path d="` + d + `" fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>`
}

var iconBodies = map[string]string{
	"play":        `<path d="M8 5.5v13a1 1 0 0 0 1.5.86l10.5-6.5a1 1 0 0 0 0-1.72L9.5 4.64A1 1 0 0 0 8 5.5z" fill="#000"/>`,
	"pause":       `<rect x="6.5" y="5" width="4" height="14" rx="1.2" fill="#000"/><rect x="13.5" y="5" width="4" height="14" rx="1.2" fill="#000"/>`,
	"previous":    `<path d="M19 6.2v11.6a.9.9 0 0 1-1.4.75L9 12.75a.9.9 0 0 1 0-1.5l8.6-5.8A.9.9 0 0 1 19 6.2z" fill="#000"/><rect x="5" y="5.5" width="2.5" height="13" rx="1.2" fill="#000"/>`,
	"next":        `<path d="M5 6.2v11.6a.9.9 0 0 0 1.4.75l8.6-5.8a.9.9 0 0 0 0-1.5L6.4 5.45A.9.9 0 0 0 5 6.2z" fill="#000"/><rect x="16.5" y="5.5" width="2.5" height="13" rx="1.2" fill="#000"/>`,
	"heart":       `<path d="M12 20s-7.5-4.6-7.5-10.1A4.4 4.4 0 0 1 12 7.3a4.4 4.4 0 0 1 7.5 2.6C19.5 15.4 12 20 12 20z" fill="none" stroke="#000" stroke-width="1.8" stroke-linejoin="round"/>`,
	"heartFilled": `<path d="M12 20s-7.5-4.6-7.5-10.1A4.4 4.4 0 0 1 12 7.3a4.4 4.4 0 0 1 7.5 2.6C19.5 15.4 12 20 12 20z" fill="#000"/>`,
	"shuffle":     stroke("M16 3h5v5") + stroke("M4 20 21 3") + stroke("M21 16v5h-5") + stroke("m15 15 6 6") + stroke("m4 4 5 5"),
	"repeat":      stroke("m17 2 4 4-4 4") + stroke("M3 11v-1a4 4 0 0 1 4-4h14") + stroke("m7 22-4-4 4-4") + stroke("M21 13v1a4 4 0 0 1-4 4H3"),
	"repeatOne":   stroke("m17 2 4 4-4 4") + stroke("M3 11v-1a4 4 0 0 1 4-4h14") + stroke("m7 22-4-4 4-4") + stroke("M21 13v1a4 4 0 0 1-4 4H3") + stroke("M11 10h1v4"),
	"volume":      stroke("M11 5 6 9H2v6h4l5 4V5z") + stroke("M15.54 8.46a5 5 0 0 1 0 7.07"),
	"queue":       stroke("M21 15V6") + ring(18.5, 18, 2.5) + stroke("M12 12H3") + stroke("M16 6H3") + stroke("M12 18H3"),
	"search":      `<circle cx="11" cy="11" r="8" fill="none" stroke="#000" stroke-width="1.8"/>` + stroke("m21 21-4.3-4.3"),
	"home":        stroke("m3 9 9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z") + stroke("M9 22V12h6v10"),
	"library":     stroke("m16 6 4 14") + stroke("M12 6v14") + stroke("M8 8v12") + stroke("M4 4v16"),
	"sun": `<circle cx="12" cy="12" r="4" fill="none" stroke="#000" stroke-width="1.8"/>` + stroke("M12 2v2") + stroke("M12 20v2") +
		stroke("m4.93 4.93 1.41 1.41") + stroke("m17.66 17.66 1.41 1.41") + stroke("M2 12h2") + stroke("M20 12h2") +
		stroke("m6.34 17.66-1.41 1.41") + stroke("m19.07 4.93-1.41 1.41"),
	"moon": stroke("M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"),
	"settings": `<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z" fill="none" stroke="#000" stroke-width="1.8" stroke-linejoin="round"/>` +
		`<circle cx="12" cy="12" r="3" fill="none" stroke="#000" stroke-width="1.8"/>`,
	"plus":        stroke("M12 5v14") + stroke("M5 12h14"),
	"clock":       `<circle cx="12" cy="12" r="10" fill="none" stroke="#000" stroke-width="1.8"/>` + stroke("M12 6v6l4 2"),
	"close":       stroke("M18 6 6 18") + stroke("m6 6 12 12"),
	"check":       stroke("M20 6 9 17l-5-5"),
	"more":        `<circle cx="12" cy="5" r="1.7" fill="#000"/><circle cx="12" cy="12" r="1.7" fill="#000"/><circle cx="12" cy="19" r="1.7" fill="#000"/>`,
	"trash":       stroke("M3 6h18") + stroke("M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6") + stroke("M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"),
	"at":          `<circle cx="12" cy="12" r="4" fill="none" stroke="#000" stroke-width="1.8"/>` + stroke("M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"),
	"logout":      stroke("M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4") + stroke("m16 17 5-5-5-5") + stroke("M21 12H9"),
	"user":        `<circle cx="12" cy="8" r="4" fill="none" stroke="#000" stroke-width="1.8"/>` + stroke("M4 21a8 8 0 0 1 16 0"),
	"note":        stroke("M9 18V5l12-2v13") + `<circle cx="6" cy="18" r="3" fill="#000"/><circle cx="18" cy="16" r="3" fill="#000"/>`,
	"playNext":    stroke("M3 6h12") + stroke("M3 12h12") + stroke("M3 18h8") + `<path d="m17 14 4 3-4 3z" fill="#000"/>`,
	"playlistAdd": stroke("M3 6h12") + stroke("M3 12h12") + stroke("M3 18h8") + stroke("M18 12v6") + stroke("m15 15 3-3 3 3"),
	"back":        stroke("m12 19-7-7 7-7") + stroke("M19 12H5"),
	"alert":       stroke("m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 20h16a2 2 0 0 0 1.73-2Z") + stroke("M12 9v4") + stroke("M12 17h.01"),
	"mic":         stroke("M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z") + stroke("M19 10v2a7 7 0 0 1-14 0v-2") + stroke("M12 19v3"),
	"sparkle":     stroke("M12 3l2 5.2L19.2 10 14 12l-2 5.2L10 12 4.8 10 10 8.2z") + stroke("M19 16l.7 1.8 1.8.7-1.8.7L19 21l-.7-1.8-1.8-.7 1.8-.7z"),
	// Значки настроений.
	"navigation": stroke("m3 11 19-9-9 19-2-8-8-2z"),
	"disc":       ring(12, 12, 10) + ring(12, 12, 2),
	"dumbbell": stroke("m6.5 6.5 11 11") + stroke("m21 21-1-1") + stroke("m3 3 1 1") + stroke("m18 22 4-4") +
		stroke("m2 6 4-4") + stroke("m3 10 7-7") + stroke("m14 21 7-7"),
	"coffee": stroke("M10 2v2") + stroke("M14 2v2") + stroke("M6 2v2") +
		stroke("M16 8a1 1 0 0 1 1 1v8a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4V9a1 1 0 0 1 1-1h14a4 4 0 1 1 0 8h-1"),
	"flame": stroke("M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.07-2.14-.22-4.05 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.15.43-2.29 1-3a2.5 2.5 0 0 0 2.5 2.5z"),
	"radio": stroke("M4.9 19.1C1 15.2 1 8.8 4.9 4.9") + stroke("M7.8 16.2c-2.3-2.3-2.3-6.1 0-8.5") + ring(12, 12, 2) +
		stroke("M16.2 7.8c2.3 2.3 2.3 6.1 0 8.5") + stroke("M19.1 4.9C23 8.8 23 15.1 19.1 19"),
	"piano": `<rect x="2" y="5" width="20" height="14" rx="2" fill="none" stroke="#000" stroke-width="1.8"/>` +
		stroke("M6 5v14") + stroke("M10 5v14") + stroke("M14 5v14") + stroke("M18 5v14"),
	"film": `<rect x="2" y="2" width="20" height="20" rx="2.2" fill="none" stroke="#000" stroke-width="1.8"/>` +
		stroke("M7 2v20") + stroke("M17 2v20") + stroke("M2 12h20") + stroke("M2 7h5") + stroke("M2 17h5") + stroke("M17 17h5") + stroke("M17 7h5"),
	"guitar":   ring(9, 15, 5) + ring(9, 15, 1.6) + stroke("M12.5 11.5 20 4") + stroke("m18 2 4 4"),
	"rewind":   stroke("M11 19 2 12l9-7v14z") + stroke("M22 19l-9-7 9-7v14z"),
	"send":     stroke("m22 2-7 20-4-9-9-4z") + stroke("M22 2 11 13"),
	"download": stroke("M12 3v12") + stroke("m7 10 5 5 5-5") + stroke("M5 21h14"),
	"compass":  ring(12, 12, 10) + stroke("m16.24 7.76-2.12 6.36-6.36 2.12 2.12-6.36z"),
}

// ring — контур окружности для значка.
func ring(cx, cy, r float64) string {
	return fmt.Sprintf(`<circle cx="%g" cy="%g" r="%g" fill="none" stroke="#000" stroke-width="1.8"/>`, cx, cy, r)
}

// iconSources — все значки по имени: подборки берут значок по строке из
// своего описания. Заполняется в loadIcons.
var iconSources map[string]*svg.Source

// iconByName возвращает значок по имени; для неизвестного — ноту.
func iconByName(name string) *svg.Source {
	if s, ok := iconSources[name]; ok {
		return s
	}
	return iconSources["note"]
}

func loadIcons() (*icons, error) {
	src := make(map[string]*svg.Source, len(iconBodies))
	for name, body := range iconBodies {
		s, err := svg.Parse(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + body + `</svg>`))
		if err != nil {
			return nil, err
		}
		src[name] = s
	}
	iconSources = src
	return &icons{
		play: src["play"], pause: src["pause"], previous: src["previous"], next: src["next"],
		heart: src["heart"], heartFilled: src["heartFilled"],
		shuffle: src["shuffle"], repeat: src["repeat"], repeatOne: src["repeatOne"],
		volume: src["volume"], search: src["search"], queue: src["queue"],
		home: src["home"], library: src["library"], sun: src["sun"], moon: src["moon"], settings: src["settings"],
		plus: src["plus"], clock: src["clock"], close: src["close"], check: src["check"], more: src["more"],
		trash: src["trash"], at: src["at"], logout: src["logout"], user: src["user"],
		note: src["note"], playNext: src["playNext"], playlistAdd: src["playlistAdd"],
		back: src["back"], alert: src["alert"], mic: src["mic"], sparkle: src["sparkle"],
		radio: src["radio"], send: src["send"], download: src["download"],
		compass: src["compass"],
	}, nil
}
