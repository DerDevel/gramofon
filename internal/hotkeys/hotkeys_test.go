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
		xproto.Keysym(0x70):       38,  // p
		xproto.Keysym(0xffc5):     71,  // F8
		xproto.Keysym(0x1008ff14): 144, // XF86XK_AudioPlay
	}}
	code, mods, err := m.resolve("Ctrl+Alt+P")
	if err != nil || code != 38 || mods != ctrlMask|altMask {
		t.Errorf("resolve Ctrl+Alt+P: %d, %v, %v", code, mods, err)
	}
	if code, _, _ = m.resolve("Ctrl+Shift+F8"); code != 71 {
		t.Errorf("resolve Ctrl+Shift+F8: keycode %d", code)
	}
	// Спец-клавиша без модификаторов годится: она ничего не печатает.
	if code, mods, err = m.resolve("F8"); err != nil || code != 71 || mods != 0 {
		t.Errorf("resolve F8 без модификаторов: %d, %v, %v", code, mods, err)
	}
	if code, _, err = m.resolve("AudioPlay"); err != nil || code != 144 {
		t.Errorf("resolve AudioPlay: %d, %v", code, err)
	}
	// Буква и Shift+буква — нет: перекрыли бы набор текста.
	if _, _, err := m.resolve("P"); err == nil {
		t.Error("одиночная буква без модификатора не должна приниматься")
	}
	if _, _, err := m.resolve("Shift+P"); err == nil {
		t.Error("Shift+буква без Ctrl/Alt/Super не должна приниматься")
	}
	if _, _, err := m.resolve("Ctrl"); err == nil {
		t.Error("модификатор без клавиши не должен приниматься")
	}
	if _, _, err := m.resolve("Ctrl+Не-клавиша"); err == nil {
		t.Error("неизвестная клавиша должна давать ошибку")
	}
}

func TestSpecialAlone(t *testing.T) {
	for _, name := range []string{"F1", "F9", "F24", "Pause", "Print", "ScrollLock", "Left", "PageUp", "AudioPlay", "VolumeDown"} {
		if !SpecialAlone(name) {
			t.Errorf("%s: спец-клавиша без модификаторов должна приниматься", name)
		}
	}
	for _, name := range []string{"P", "1", "-", "Space", "Enter", "Tab", "Backspace", "Escape", "Ctrl", "F0", "F25"} {
		if SpecialAlone(name) {
			t.Errorf("%s: не должна захватываться без модификаторов", name)
		}
	}
}
