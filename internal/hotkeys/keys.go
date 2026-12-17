package hotkeys

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jezek/xgb/xproto"
)

// resolve разбирает запись («Ctrl+Alt+P») в keycode и модификаторы X11;
// берёт mutex сам, поэтому годится для вызова вне Apply.
func (m *Manager) resolve(accel string) (xproto.Keycode, uint16, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resolveLocked(accel)
}

// resolveLocked — разбор записи без захвата mutex'а: Apply держит m.mu и
// зовёт только этот вариант, иначе взаимная блокировка на нереентерабельном
// мьютексе.
func (m *Manager) resolveLocked(accel string) (xproto.Keycode, uint16, error) {
	var mods uint16
	var name string
	for _, part := range strings.Split(strings.TrimSpace(accel), "+") {
		part = strings.TrimSpace(part)
		switch strings.ToLower(part) {
		case "":
			continue
		case "ctrl", "control":
			mods |= ctrlMask
		case "alt":
			mods |= altMask
		case "shift":
			mods |= shiftMask
		case "super", "meta", "win":
			mods |= superMask
		default:
			name = part
		}
	}
	// Без модификаторов годится только спец-клавиша: буква или цифра без
	// Ctrl/Alt/Super перекрыла бы обычный набор текста во всех программах.
	if name == "" || (mods&(ctrlMask|altMask|superMask) == 0 && !SpecialAlone(name)) {
		return 0, 0, fmt.Errorf("нужны Ctrl, Alt, Super или спец-клавиша: %s", accel)
	}
	keysym, err := keysymOf(name)
	if err != nil {
		return 0, 0, err
	}
	keycode, ok := m.keymap[xproto.Keysym(keysym)]
	if !ok || keycode == 0 {
		return 0, 0, fmt.Errorf("на этой раскладке нет клавиши %s", name)
	}
	return keycode, mods, nil
}

// SpecialAlone — клавиша, которую можно захватывать без модификаторов: она
// ничего не печатает, поэтому обычный набор текста не перекроет. F-клавиши,
// Pause, Print, навигация и медиа-клавиши.
func SpecialAlone(name string) bool {
	if len(name) >= 2 && name[0] == 'F' {
		if n, err := strconv.Atoi(name[1:]); err == nil && 1 <= n && n <= 24 {
			return true
		}
	}
	switch name {
	case "Pause", "ScrollLock", "Print", "Insert", "Delete",
		"Home", "End", "PageUp", "PageDown", "Left", "Up", "Right", "Down",
		"VolumeDown", "VolumeUp", "AudioMute",
		"AudioPlay", "AudioStop", "AudioPrev", "AudioNext", "AudioPause":
		return true
	}
	return false
}

// keysymOf — keysym клавиши по её записи: буквы и цифры — их коды,
// F1–F24 и знаки — фиксированные keysyms X11.
func keysymOf(name string) (uint32, error) {
	if len(name) == 1 {
		c := name[0]
		switch {
		case c >= 'a' && c <= 'z':
			return uint32(c), nil
		case c >= 'A' && c <= 'Z':
			return uint32(c - 'A' + 'a'), nil
		case c >= '0' && c <= '9':
			return uint32(c), nil
		}
	}
	if len(name) >= 2 && (name[0] == 'F' || name[0] == 'f') {
		var n int
		ok := true
		for _, c := range name[1:] {
			if c < '0' || c > '9' {
				ok = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if ok && 1 <= n && n <= 24 {
			return 0xffbe + uint32(n) - 1, nil // XK_F1 = 0xffbe
		}
	}
	keysyms := map[string]uint32{
		"-":     0x2d, // XK_minus
		"=":     0x3d, // XK_equal
		"[":     0x5b, // XK_bracketleft
		"]":     0x5d, // XK_bracketright
		"\\":    0x5c, // XK_backslash
		";":     0x3b, // XK_semicolon
		"'":     0x27, // XK_apostrophe
		",":     0x2c, // XK_comma
		".":     0x2e, // XK_period
		"/":     0x2f, // XK_slash
		"`":     0x60, // XK_grave
		"Space": 0x20, // XK_space
		// Спец-клавиши без модификаторов ([[SpecialAlone]]).
		"Pause":      0xff13, // XK_Pause
		"ScrollLock": 0xff14, // XK_Scroll_Lock
		"Delete":     0xffff, // XK_Delete
		"Home":       0xff50, // XK_Home
		"Left":       0xff51, // XK_Left
		"Up":         0xff52, // XK_Up
		"Right":      0xff53, // XK_Right
		"Down":       0xff54, // XK_Down
		"PageUp":     0xff55, // XK_Page_Up
		"PageDown":   0xff56, // XK_Page_Down
		"End":        0xff57, // XK_End
		"Print":      0xff61, // XK_Print
		"Insert":     0xff63, // XK_Insert
		// Медиа-клавиши. В окне захвата их не поймать — GOUI отдаёт их как
		// Unknown без кода; привязку можно вписать в settings.json руками.
		"VolumeDown": 0x1008ff11, // XF86XK_AudioLowerVolume
		"AudioMute":  0x1008ff12, // XF86XK_AudioMute
		"VolumeUp":   0x1008ff13, // XF86XK_AudioRaiseVolume
		"AudioPlay":  0x1008ff14, // XF86XK_AudioPlay
		"AudioStop":  0x1008ff15, // XF86XK_AudioStop
		"AudioPrev":  0x1008ff16, // XF86XK_AudioPrev
		"AudioNext":  0x1008ff17, // XF86XK_AudioNext
		"AudioPause": 0x1008ff31, // XF86XK_AudioPause
	}
	if v, ok := keysyms[name]; ok {
		return v, nil
	}
	return 0, fmt.Errorf("неизвестная клавиша %s", name)
}

// refreshKeymap строит карту keysym → keycode по раскладке X-сервера.
// Вызывается при открытии соединения; смена раскладки на лету не
// отслеживается — перезапуск приложения перевбирает карту.
func (m *Manager) refreshKeymap() {
	setup := xproto.Setup(m.conn)
	first, last := setup.MinKeycode, setup.MaxKeycode
	if last < first {
		return
	}
	reply, err := xproto.GetKeyboardMapping(m.conn, first, uint8(last-first+1)).Reply()
	if err != nil {
		return
	}
	per := int(reply.KeysymsPerKeycode)
	if per == 0 {
		return
	}
	m.keymap = map[xproto.Keysym]xproto.Keycode{}
	for i, sym := range reply.Keysyms {
		if sym == 0 {
			continue
		}
		code := first + xproto.Keycode(i/per)
		if _, ok := m.keymap[sym]; !ok {
			m.keymap[sym] = code // первый keycode клавиши
		}
	}
}
