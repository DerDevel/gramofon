package hotkeys

import (
	"fmt"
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
	if name == "" || mods&(ctrlMask|altMask|superMask) == 0 {
		return 0, 0, fmt.Errorf("нужны Ctrl, Alt или Super: %s", accel)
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

// keysymOf — keysym клавиши по её записи: буквы и цифры — их коды,
// F1–F12 и знаки — фиксированные keysyms X11.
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
	if len(name) == 2 && (name[0] == 'F' || name[0] == 'f') {
		var n int
		for _, c := range name[1:] {
			if c < '0' || c > '9' {
				return 0, fmt.Errorf("неизвестная клавиша %s", name)
			}
			n = n*10 + int(c-'0')
		}
		if n >= 1 && n <= 12 {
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
