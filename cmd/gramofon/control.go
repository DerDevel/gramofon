// Управление запущенным плеером извне: команда вида «gramofon play-pause»
// посылает MPRIS-вызов на шину сеанса и завершается. Так плеером управляют
// глобальные комбинации клавиш ОС — в GNOME это «Настройки → Клавиатура →
// Комбинации клавиш → свои», команда — путь к gramofon с аргументом.
package main

import (
	"fmt"
	"os"

	"github.com/godbus/dbus/v5"

	"gramofon/internal/desktop"
)

// control посылает команду плееру и сообщает, распознан ли аргумент.
func control(arg string) bool {
	methods := map[string]string{
		"play-pause": "org.mpris.MediaPlayer2.Player.PlayPause",
		"play":       "org.mpris.MediaPlayer2.Player.Play",
		"pause":      "org.mpris.MediaPlayer2.Player.Pause",
		"next":       "org.mpris.MediaPlayer2.Player.Next",
		"prev":       "org.mpris.MediaPlayer2.Player.Previous",
		"stop":       "org.mpris.MediaPlayer2.Player.Stop",
	}
	method, ok := methods[arg]
	if !ok {
		return false
	}

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		fmt.Fprintln(os.Stderr, "нет шины сеанса:", err)
		return true
	}
	defer conn.Close()

	var owned bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, desktop.MediaName).Store(&owned); err != nil || !owned {
		fmt.Fprintln(os.Stderr, "Граммофон не запущен")
		return true
	}
	if err := conn.Object(desktop.MediaName, desktop.MediaPath).Call(method, 0).Err; err != nil {
		fmt.Fprintln(os.Stderr, "плеер не ответил:", err)
		os.Exit(1)
	}
	return true
}
