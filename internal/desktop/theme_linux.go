//go:build linux

package desktop

import (
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

// Портал рабочего стола — единый способ узнать настройки среды (GNOME, KDE…),
// не разбирая форматы хранения каждой из них.
const (
	portalBus       = "org.freedesktop.portal.Desktop"
	portalPath      = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalSettings  = "org.freedesktop.portal.Settings"
	appearanceClass = "org.freedesktop.appearance"
	colorSchemeKey  = "color-scheme"
)

// WatchTheme узнаёт системную тему через портал XDG и следит за её изменениями:
// onChange вызывается, как только портал ответит, и далее при каждой смене.
// Если портала нет (нет D-Bus), onChange один раз получает NoPreference.
// После stop новых вызовов не будет.
func WatchTheme(onChange func(Scheme)) (stop func()) {
	var stopped atomic.Bool
	done := make(chan struct{})
	go func() {
		conn, err := dbus.SessionBus()
		if err != nil {
			notify(&stopped, onChange, NoPreference)
			return
		}
		defer conn.Close()
		portal := conn.Object(portalBus, portalPath)

		notify(&stopped, onChange, readScheme(portal))

		// Подписка только на нужный сигнал: остальное шина может не присылать.
		rules := []dbus.MatchOption{
			dbus.WithMatchObjectPath(portalPath), dbus.WithMatchInterface(portalSettings),
			dbus.WithMatchMember("SettingChanged"), dbus.WithMatchArg(0, appearanceClass),
			dbus.WithMatchArg(1, colorSchemeKey),
		}
		if err := conn.AddMatchSignal(rules...); err != nil {
			return
		}
		signals := make(chan *dbus.Signal, 4)
		conn.Signal(signals)
		defer conn.RemoveSignal(signals)
		for {
			select {
			case sig := <-signals:
				if len(sig.Body) == 3 {
					notify(&stopped, onChange, schemeOf(sig.Body[2]))
				}
			case <-done:
				return
			}
		}
	}()
	return func() {
		stopped.Store(true)
		close(done)
	}
}

func notify(stopped *atomic.Bool, onChange func(Scheme), s Scheme) {
	if !stopped.Load() {
		onChange(s)
	}
}

// readScheme читает color-scheme: 1 — тёмная, 2 — светлая, 0 — без предпочтений.
func readScheme(portal dbus.BusObject) Scheme {
	var v dbus.Variant
	if err := portal.Call(portalSettings+".Read", 0, appearanceClass, colorSchemeKey).Store(&v); err != nil {
		return NoPreference
	}
	return schemeOf(v)
}

// schemeOf снимает обёртки вариантов ( портал вкладывает значение дважды)
// и превращает число в тему: 1 — тёмная, 2 — светлая, остальное — без предпочтений.
func schemeOf(value any) Scheme {
	for {
		v, ok := value.(dbus.Variant)
		if !ok {
			break
		}
		value = v.Value()
	}
	if n, ok := value.(uint32); ok {
		switch n {
		case 1:
			return PreferDark
		case 2:
			return PreferLight
		}
	}
	return NoPreference
}
