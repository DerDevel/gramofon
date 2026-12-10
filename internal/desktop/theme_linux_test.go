//go:build linux

package desktop

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestSchemeOf(t *testing.T) {
	for value, want := range map[any]Scheme{
		dbus.MakeVariant(dbus.MakeVariant(uint32(0))): NoPreference,
		dbus.MakeVariant(dbus.MakeVariant(uint32(1))): PreferDark,
		dbus.MakeVariant(dbus.MakeVariant(uint32(2))): PreferLight,
		dbus.MakeVariant(dbus.MakeVariant(uint32(7))): NoPreference,
		dbus.MakeVariant(dbus.MakeVariant("dark")):    NoPreference,
		dbus.MakeVariant(uint32(1)):                   PreferDark,
		uint32(1):                                     PreferDark, // и вовсе без обёртки
	} {
		if got := schemeOf(value); got != want {
			t.Errorf("schemeOf(%v) = %v, want %v", value, got, want)
		}
	}
}

// TestPortalTheme — живая проверка настоящего портала; в режиме -short
// пропускается. Если портала нет в системе, тест тоже пропускается.
func TestPortalTheme(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	got := make(chan Scheme, 1)
	stop := WatchTheme(func(s Scheme) { got <- s })
	defer stop()
	select {
	case s := <-got:
		if s == NoPreference {
			t.Skip("портал рабочего стола не ответил: " + s.String())
		}
		t.Logf("системная тема: %v", s)
	case <-time.After(5 * time.Second):
		t.Fatal("портал не ответил за 5 с")
	}
}
