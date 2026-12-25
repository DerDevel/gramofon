// Package hotkeys — системные комбинации клавиш через X11 (XGrabKey).
// Комбинации назначаются в настройках приложения и срабатывают из любой
// программы: X-сервер доставляет нажатие клиенту, который сделал захват,
// независимо от того, где фокус. В сеансе Wayland (XWayland) — с ограничением,
// см. UnderWayland.
//
// Соединение своё, отдельное от интерфейса: захват и приём нажатий не
// зависят от цикла интерфейса.
package hotkeys

import (
	"errors"
	"os"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// Binding — комбинация для действия: запись вида «Ctrl+Alt+P».
type Binding struct {
	Action string
	Accel  string
}

// grabbed — активный захват одного (keycode, модификаторы).
type grabbed struct {
	action  string
	keycode xproto.Keycode
	mods    uint16
	base    bool     // захват самой комбинации удался
	locks   []uint16 // варианты с CapsLock/NumLock, какие удалось захватить
}

// Модификаторы X11 (те же биты, что в type_linux.go GOUI).
const (
	shiftMask = 1 << 0
	lockMask  = 1 << 1
	ctrlMask  = 1 << 2
	altMask   = 1 << 3
	mod2Mask  = 1 << 4 // NumLock
	superMask = 1 << 6
)

// Manager захватывает комбинации на корневом окне X-сервера.
type Manager struct {
	mu       sync.Mutex
	conn     *xgb.Conn
	root     xproto.Window
	keymap   map[xproto.Keysym]xproto.Keycode // keysym → keycode текущей раскладки
	onAction func(action string)
	grabs    []grabbed
}

// ErrNoDisplay — X-дисплей недоступен.
var ErrNoDisplay = errors.New("нет X-дисплея")

// New открывает собственное X-соединение и запускает приём нажатий.
// onAction вызывается из горутины приёма.
func New(onAction func(action string)) (*Manager, error) {
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, ErrNoDisplay
	}
	setup := xproto.Setup(conn)
	m := &Manager{
		conn:     conn,
		root:     setup.DefaultScreen(conn).Root,
		onAction: onAction,
	}
	// Нажатия пассивных захватов приходят на корневое окно — подписываемся.
	m.mu.Lock()
	if cookie := xproto.ChangeWindowAttributesChecked(conn, m.root, uint32(xproto.EventMaskKeyPress), []uint32{uint32(xproto.EventMaskKeyPress)}); cookie.Check() != nil {
		m.mu.Unlock()
		conn.Close()
		return nil, ErrNoDisplay
	}
	m.refreshKeymap()
	m.mu.Unlock()
	go func() {
		for {
			ev, err := conn.WaitForEvent()
			if err != nil || ev == nil {
				return // соединение закрыто
			}
			if key, ok := ev.(xproto.KeyPressEvent); ok {
				m.dispatch(key.Detail, key.State)
			}
		}
	}()
	return m, nil
}

// Close снимает все захваты и закрывает X-соединение.
func (m *Manager) Close() {
	m.mu.Lock()
	grabs := m.grabs
	m.grabs = nil
	m.mu.Unlock()
	for _, g := range grabs {
		g.ungrab(m.conn, m.root)
	}
	m.conn.Close()
}

// ungrab снимает захваты, какие удалось поставить; mu удерживается или
// захваты уже никому не принадлежат.
func (g grabbed) ungrab(conn *xgb.Conn, root xproto.Window) {
	if g.base {
		xproto.UngrabKey(conn, g.keycode, root, g.mods)
	}
	for _, extra := range g.locks {
		xproto.UngrabKey(conn, g.keycode, root, extra)
	}
}

// Apply приводит захваты к списку привязок: лишние снимает, новые ставит.
// Ошибки отдельных захватов (комбинация уже занята другой программой)
// пропускаются — остальные работают.
func (m *Manager) Apply(bindings []Binding) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, g := range m.grabs {
		g.ungrab(m.conn, m.root)
	}
	m.grabs = nil

	for _, b := range bindings {
		keycode, mods, err := m.resolveLocked(b.Accel)
		if err != nil {
			continue // неизвестная клавиша — привязка пропускается
		}
		grab := grabbed{action: b.Action, keycode: keycode, mods: mods}
		grab.base = xproto.GrabKeyChecked(m.conn, true, m.root, mods, keycode, xproto.GrabModeAsync, xproto.GrabModeAsync).Check() == nil
		// Захват не различает замки сам: с CapsLock или NumLock модификаторы
		// иные, поэтому ставятся и варианты с ними.
		for _, lock := range []uint16{lockMask, mod2Mask, lockMask | mod2Mask} {
			if xproto.GrabKeyChecked(m.conn, true, m.root, mods|lock, keycode, xproto.GrabModeAsync, xproto.GrabModeAsync).Check() == nil {
				grab.locks = append(grab.locks, mods|lock)
			}
		}
		m.grabs = append(m.grabs, grab)
	}
}

// TestGrab пробует захватить комбинацию и сразу снимает захват: проверка
// «не держит ли её другая программа» перед сохранением привязки (GNOME, к
// примеру, держит свои комбинации на корневом окне). Ошибка — и запись,
// и разбора комбинации.
func (m *Manager) TestGrab(accel string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	keycode, mods, err := m.resolveLocked(accel)
	if err != nil {
		return err
	}
	if err := xproto.GrabKeyChecked(m.conn, true, m.root, mods, keycode, xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
		return err
	}
	xproto.UngrabKey(m.conn, keycode, m.root, mods)
	return nil
}

// UnderWayland — приложение работает через XWayland в сеансе Wayland. Такие
// сеансы передают X-серверу нажатия, только пока фокус у окна X11-программы
// (само приложение — тоже такая); в окнах Wayland-программ комбинации молчат.
func UnderWayland() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

func (m *Manager) dispatch(keycode xproto.Keycode, state uint16) {
	core := state & uint16(shiftMask|lockMask|ctrlMask|altMask|mod2Mask|superMask)
	core &^= lockMask | mod2Mask // замки не участвуют в сравнении
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.grabs {
		if g.keycode == keycode && g.mods == core {
			if m.onAction != nil {
				m.onAction(g.action)
			}
			return
		}
	}
}
