// Package globalkeys — системные комбинации клавиш через портал рабочего
// стола (org.freedesktop.portal.GlobalShortcuts). Среда показывает
// стандартный диалог назначения, запоминает выбранные клавиши (они действуют
// во всей системе, в любом приложении) и присылает сигнал при нажатии.
//
// Один сеанс на жизнь приложения: «play-pause», «next», «prev» становятся
// действиями плеера. Назначение — по кнопке в настройках.
package globalkeys

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Shortcut — действие, которое должно срабатывать из любой программы.
type Shortcut struct {
	ID    string // короткий идентификатор, например «play-pause»
	Title string // подпись в диалоге назначения
}

const (
	portalService = "org.freedesktop.portal.Desktop"
	portalObject  = "/org/freedesktop/portal/desktop"
	portalIface   = "org.freedesktop.portal.GlobalShortcuts"
	requestIface  = "org.freedesktop.portal.Request"
	grantTimeout  = 5 * time.Minute // диалог назначения может висеть, пока человек не решит
)

// ErrUnsupported — среда не предоставляет портал глобальных комбинаций.
var ErrUnsupported = errors.New("среда не поддерживает глобальные комбинации клавиш")

// Handle — живой сеанс комбинаций.
type Handle struct {
	mu     sync.Mutex
	next   chan *dbus.Signal
	stop   func()
	closed chan struct{}
	once   sync.Once
}

// Close завершает сеанс и прекращает приём нажатий.
func (h *Handle) Close() {
	h.once.Do(func() { close(h.closed) })
	if h.stop != nil {
		h.stop()
	}
}

type response struct {
	code    uint32
	results map[string]dbus.Variant
}

// Acquire запрашивает сеанс комбинаций и показывает диалог назначения.
// activated вызывается с идентификатором нажатой комбинации из любой точки
// системы. Ошибка означает, что портала нет (не GNOME) или пользователь
// отказался назначать.
func Acquire(shortcuts []Shortcut, activated func(id string)) (*Handle, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, ErrUnsupported
	}
	h := &Handle{closed: make(chan struct{})}
	obj := conn.Object(portalService, portalObject)

	// Имя нашего соединения участвует в пути объекта запроса.
	names := conn.Names()
	if len(names) == 0 {
		conn.Close()
		return nil, ErrUnsupported
	}
	sender := strings.TrimPrefix(names[0], ":")
	if sender == "" {
		conn.Close()
		return nil, ErrUnsupported
	}
	token := fmt.Sprintf("gramofon%d", time.Now().UnixNano()%1e9)
	requestPath := func(handleToken string) dbus.ObjectPath {
		return dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/request/%s/%s", sender, handleToken))
	}

	// Все сигналы соединения читает один цикл: ответы запросов развозит по
	// ожидающим, нажатия комбинаций отдаёт приложению.
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	waiters := map[dbus.ObjectPath]chan response{}
	var mu sync.Mutex

	go func() {
		for {
			select {
			case <-h.closed:
				return
			case sig, ok := <-signals:
				if !ok {
					return
				}
				switch {
				case sig.Name == requestIface+".Response":
					var res response
					if len(sig.Body) >= 2 {
						res.code, _ = sig.Body[0].(uint32)
						res.results, _ = sig.Body[1].(map[string]dbus.Variant)
					}
					mu.Lock()
					wait, ok := waiters[sig.Path]
					if ok {
						delete(waiters, sig.Path)
					}
					mu.Unlock()
					if ok {
						wait <- res
					}
				case sig.Name == portalIface+".Activated" && len(sig.Body) >= 2:
					if id, ok := sig.Body[1].(string); ok {
						activated(id)
					}
				}
			}
		}
	}()
	h.stop = func() { conn.Close() }

	// waitResponse ждёт ответ конкретного запроса по его пути.
	waitResponse := func(ctx context.Context, path dbus.ObjectPath) (response, error) {
		wait := make(chan response, 1)
		mu.Lock()
		waiters[path] = wait
		mu.Unlock()
		select {
		case res := <-wait:
			return res, nil
		case <-ctx.Done():
			mu.Lock()
			delete(waiters, path)
			mu.Unlock()
			return response{}, ctx.Err()
		}
	}

	// CreateSession: сеанс комбинаций; ручка сеанса приходит в ответе.
	ctx, cancel := context.WithTimeout(context.Background(), grantTimeout)
	defer cancel()
	sessionToken := token + "session"
	call := obj.CallWithContext(ctx, portalIface+".CreateSession", 0,
		map[string]dbus.Variant{"handle_token": dbus.MakeVariant(sessionToken)})
	if call.Err != nil {
		conn.Close()
		return nil, ErrUnsupported
	}
	res, err := waitResponse(ctx, requestPath(sessionToken))
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err != nil || res.code != 0 {
		conn.Close()
		return nil, ErrUnsupported
	}
	sessionV, ok := res.results["session_handle"]
	if !ok {
		conn.Close()
		return nil, ErrUnsupported
	}
	session, ok := sessionV.Value().(dbus.ObjectPath)
	if !ok {
		conn.Close()
		return nil, ErrUnsupported
	}

	// BindShortcuts: среда показывает диалог назначения выбранных клавиш.
	bindToken := token + "bind"
	units := make([]binding, 0, len(shortcuts))
	for _, s := range shortcuts {
		units = append(units, binding{
			ID: s.ID,
			Variant: map[string]dbus.Variant{
				"description":        dbus.MakeVariant(s.Title),
				"preferred_language": dbus.MakeVariant(""),
			},
		})
	}
	call = obj.CallWithContext(ctx, portalIface+".BindShortcuts", 0, session, units, "", map[string]dbus.Variant{"handle_token": dbus.MakeVariant(bindToken)})
	if call.Err != nil {
		conn.Close()
		return nil, ErrUnsupported
	}
	if res, err := waitResponse(ctx, requestPath(bindToken)); err != nil || res.code != 0 {
		conn.Close()
		return nil, ErrUnsupported
	}
	return h, nil
}

// binding — строка списка BindShortcuts: (идентификатор, свойства).
type binding struct {
	ID      string
	Variant map[string]dbus.Variant
}
