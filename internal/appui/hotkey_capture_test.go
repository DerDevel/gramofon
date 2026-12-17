package appui

import (
	"testing"

	"github.com/golang-gui/goui/platform/events"
)

// Правила записи нажатия в глобальную комбинацию: с модификаторами — почти
// любая клавиша, без них — только спец-клавиши (буква перекрыла бы набор
// текста во всех программах).
func TestAccelOf(t *testing.T) {
	ctrlAlt := events.ModifierControl | events.ModifierAlt
	if accel, ok := accelOf(events.KeyEvent{Key: events.KeyP, Modifiers: ctrlAlt}); !ok || accel != "Ctrl+Alt+P" {
		t.Errorf("accelOf Ctrl+Alt+P: %q, %v", accel, ok)
	}
	if accel, ok := accelOf(events.KeyEvent{Key: events.KeyP, Modifiers: events.ModifierControl}); !ok || accel != "Ctrl+P" {
		t.Errorf("accelOf Ctrl+P: %q, %v", accel, ok)
	}
	if accel, ok := accelOf(events.KeyEvent{Key: events.KeyF5, Modifiers: events.ModifierShift}); !ok || accel != "Shift+F5" {
		t.Errorf("accelOf Shift+F5: %q, %v", accel, ok)
	}
	// Спец-клавиши без модификаторов.
	for _, key := range []events.Key{events.KeyF9, events.KeyPause, events.KeyArrowLeft, events.KeyPrintScreen, events.KeyPageUp} {
		accel, ok := accelOf(events.KeyEvent{Key: key, Modifiers: 0})
		if !ok || accel == "" {
			t.Errorf("accelOf спец-клавиши %v: %q, %v", key, accel, ok)
		}
	}
	// Печатаемые без модификаторов — нет.
	for _, key := range []events.Key{events.KeyP, events.Key3, events.KeySpace, events.KeyEnter, events.KeyTab} {
		if accel, ok := accelOf(events.KeyEvent{Key: key, Modifiers: 0}); ok {
			t.Errorf("accelOf %v без модификаторов принял %q", key, accel)
		}
	}
	if _, ok := accelOf(events.KeyEvent{Key: events.KeyUnknown, Modifiers: ctrlAlt}); ok {
		t.Error("accelOf неизвестной клавиши не должен принимать")
	}
}
