package appui

import (
	"strings"

	"gramofon/internal/hotkeys"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/platform/events"
	"github.com/golang-gui/goui/ui"
)

const hotkeyCaptureID = "hotkey-capture"

// hotkeyCapture — зона захвата в окне назначения: следующее нажатое
// сочетание клавиш становится глобальной комбинацией действия, открытого
// из настроек. Esc — отмена; сочетание без Ctrl/Alt/Super не годится
// (перекрывало бы обычный набор текста), а спец-клавиша без модификаторов —
// годится: F-клавиши, Pause, стрелки ничего не печатают. Если комбинацию
// уже держит другая программа, сохранение отклоняется с сообщением, и окно
// остаётся открытым.
type hotkeyCapture struct {
	ui.ViewBase[hotkeyCapture]
	app    *App
	action string
}

func (a *App) captureZone(action string) ui.View {
	v := &hotkeyCapture{app: a, action: action}
	v.Self = v
	return v
}

func (v *hotkeyCapture) Mount(ui.BuildContext) gui.Widget {
	box := gui.NewLinearBox(layout.DirectionVertical)
	box.SetID(hotkeyCaptureID)
	box.SetFocusable(true)
	box.SetMinSize(geometry.Size{Width: 420, Height: 72})
	box.SetMaxSize(geometry.Size{Width: 420, Height: 72})
	hint := gui.NewLabel(tr("Например Ctrl+P, Shift+F7 или просто F9"))
	hint.SetWrapMode(gui.WrapWordChar)
	box.AddChild(hint)
	key := gui.NewKeyEventController()
	key.SetPhase(gui.PhaseCapture) // раньше остальных, до шорткатов приложения
	key.ConnectKeyDown(func(_ gui.EventContext, ev events.KeyEvent) { v.key(ev) })
	box.AddEventController(key)
	return box
}

func (v *hotkeyCapture) Update(ui.BuildContext, gui.Widget) {}

func (v *hotkeyCapture) Unmount(ui.BuildContext, gui.Widget) {}

// key превращает нажатие в запись глобальной комбинации.
func (v *hotkeyCapture) key(ev events.KeyEvent) {
	if ev.Key == events.KeyEscape {
		v.app.post(func() { v.app.closeDialog() })
		return
	}
	accel, ok := accelOf(ev)
	if !ok {
		return // не годится: ждём сочетание с модификатором или спец-клавишу
	}
	v.app.post(func() {
		if !v.app.applyHotkey(v.action, accel) {
			return // занято другой программой — окно остаётся открытым
		}
		v.app.closeDialog()
	})
}

// accelOf собирает запись сочетания («Ctrl+Alt+P») из нажатия; сочетание
// без Ctrl/Alt/Super принимается только для спец-клавиш — буква или цифра
// без модификаторов перекрыла бы набор текста.
func accelOf(ev events.KeyEvent) (string, bool) {
	var parts []string
	if ev.Modifiers&events.ModifierControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if ev.Modifiers&events.ModifierAlt != 0 {
		parts = append(parts, "Alt")
	}
	if ev.Modifiers&events.ModifierShift != 0 {
		parts = append(parts, "Shift")
	}
	if ev.Modifiers&events.ModifierSuper != 0 {
		parts = append(parts, "Super")
	}
	name := keyName(ev.Key)
	if name == "" || (len(parts) == 0 && !hotkeys.SpecialAlone(name)) {
		return "", false
	}
	return strings.Join(append(parts, name), "+"), true
}

// keyName — запись клавиши в привязке: буквы, цифры, F1–F12 и знаки.
func keyName(key events.Key) string {
	switch key {
	case events.KeyA:
		return "A"
	case events.KeyB:
		return "B"
	case events.KeyC:
		return "C"
	case events.KeyD:
		return "D"
	case events.KeyE:
		return "E"
	case events.KeyF:
		return "F"
	case events.KeyG:
		return "G"
	case events.KeyH:
		return "H"
	case events.KeyI:
		return "I"
	case events.KeyJ:
		return "J"
	case events.KeyK:
		return "K"
	case events.KeyL:
		return "L"
	case events.KeyM:
		return "M"
	case events.KeyN:
		return "N"
	case events.KeyO:
		return "O"
	case events.KeyP:
		return "P"
	case events.KeyQ:
		return "Q"
	case events.KeyR:
		return "R"
	case events.KeyS:
		return "S"
	case events.KeyT:
		return "T"
	case events.KeyU:
		return "U"
	case events.KeyV:
		return "V"
	case events.KeyW:
		return "W"
	case events.KeyX:
		return "X"
	case events.KeyY:
		return "Y"
	case events.KeyZ:
		return "Z"
	case events.Key0:
		return "0"
	case events.Key1:
		return "1"
	case events.Key2:
		return "2"
	case events.Key3:
		return "3"
	case events.Key4:
		return "4"
	case events.Key5:
		return "5"
	case events.Key6:
		return "6"
	case events.Key7:
		return "7"
	case events.Key8:
		return "8"
	case events.Key9:
		return "9"
	case events.KeyF1:
		return "F1"
	case events.KeyF2:
		return "F2"
	case events.KeyF3:
		return "F3"
	case events.KeyF4:
		return "F4"
	case events.KeyF5:
		return "F5"
	case events.KeyF6:
		return "F6"
	case events.KeyF7:
		return "F7"
	case events.KeyF8:
		return "F8"
	case events.KeyF9:
		return "F9"
	case events.KeyF10:
		return "F10"
	case events.KeyF11:
		return "F11"
	case events.KeyF12:
		return "F12"
	case events.KeyF13:
		return "F13"
	case events.KeyF14:
		return "F14"
	case events.KeyF15:
		return "F15"
	case events.KeyF16:
		return "F16"
	case events.KeyF17:
		return "F17"
	case events.KeyF18:
		return "F18"
	case events.KeyF19:
		return "F19"
	case events.KeyF20:
		return "F20"
	case events.KeyF21:
		return "F21"
	case events.KeyF22:
		return "F22"
	case events.KeyF23:
		return "F23"
	case events.KeyF24:
		return "F24"
	case events.KeyPause:
		return "Pause"
	case events.KeyPrintScreen:
		return "Print"
	case events.KeyScrollLock:
		return "ScrollLock"
	case events.KeyInsert:
		return "Insert"
	case events.KeyDelete:
		return "Delete"
	case events.KeyHome:
		return "Home"
	case events.KeyEnd:
		return "End"
	case events.KeyPageUp:
		return "PageUp"
	case events.KeyPageDown:
		return "PageDown"
	case events.KeyArrowLeft:
		return "Left"
	case events.KeyArrowUp:
		return "Up"
	case events.KeyArrowRight:
		return "Right"
	case events.KeyArrowDown:
		return "Down"
	case events.KeyMinus:
		return "-"
	case events.KeyEqual:
		return "="
	case events.KeyBracketLeft:
		return "["
	case events.KeyBracketRight:
		return "]"
	case events.KeyBackslash:
		return "\\"
	case events.KeySemicolon:
		return ";"
	case events.KeyQuote:
		return "'"
	case events.KeyComma:
		return ","
	case events.KeyPeriod:
		return "."
	case events.KeySlash:
		return "/"
	case events.KeyBackquote:
		return "`"
	}
	return ""
}
