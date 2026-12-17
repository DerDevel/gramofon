package hotkeys

import (
	"testing"

	"github.com/jezek/xgb/xproto"
)

// Диспетчер и разбор привязок без X-соединения: чистая логика совпадения
// (keycode, модификаторы) с захваченной комбинацией.
func TestDispatch(t *testing.T) {
	var fired string
	m := &Manager{
		grabs: []grabbed{
			{action: "play-pause", keycode: 38, mods: ctrlMask | altMask},
			{action: "next", keycode: 39, mods: ctrlMask | superMask},
		},
		onAction: func(action string) { fired = action },
	}
	m.dispatch(38, uint16(ctrlMask|altMask|mod2Mask)) // NumLock не мешает
	if fired != "play-pause" {
		t.Errorf("dispatch с NumLock: %q", fired)
	}
	m.dispatch(39, uint16(ctrlMask|superMask))
	if fired != "next" {
		t.Errorf("dispatch next: %q", fired)
	}
	fired = ""
	m.dispatch(38, uint16(ctrlMask))                   // без Alt — не та комбинация
	m.dispatch(38, uint16(ctrlMask|altMask|shiftMask)) // Shift лишний
	if fired != "" {
		t.Errorf("чужие комбинации не должны срабатывать: %q", fired)
	}
}

func TestResolve(t *testing.T) {
	m := &Manager{keymap: map[xproto.Keysym]xproto.Keycode{
		xproto.Keysym(0x70):   38, // p
		xproto.Keysym(0xffc5): 71, // F8
	}}
	code, mods, err := m.resolve("Ctrl+Alt+P")
	if err != nil || code != 38 || mods != ctrlMask|altMask {
		t.Errorf("resolve Ctrl+Alt+P: %d, %v, %v", code, mods, err)
	}
	if code, _, _ = m.resolve("Ctrl+Shift+F8"); code != 71 {
		t.Errorf("resolve Ctrl+Shift+F8: keycode %d", code)
	}
	if _, _, err := m.resolve("P"); err == nil {
		t.Error("одиночная клавиша без модификатора не должна приниматься: перекроет набор текста")
	}
	if _, _, err := m.resolve("Ctrl+Не-клавиша"); err == nil {
		t.Error("неизвестная клавиша должна давать ошибку")
	}
}
