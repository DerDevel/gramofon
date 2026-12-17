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
	"os"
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
		fmt.Fprintln(os.Stderr, "глобальные клавиши: нет шины сеанса:", err)
		return nil, ErrUnsupported
	}
	h := &Handle{closed: make(chan struct{})}
	obj := conn.Object(portalService, portalObject)

	// Имя нашего соединения участвует в пути объекта запроса: в путях D-Bus
	// двоеточия уникального имени заменяются подчёркиваниями (":1.372" →
	// «1_372») — ровно так портал строит путь сигнала Response.
	names := conn.Names()
	if len(names) == 0 {
		conn.Close()
		return nil, ErrUnsupported
	}
	sender := strings.ReplaceAll(strings.TrimPrefix(names[0], ":"), ".", "_")
	if sender == "" {
		conn.Close()
		return nil, ErrUnsupported
	}
	fmt.Fprintln(os.Stderr, "глобальные клавиши: шину открыли, sender", sender)
	token := fmt.Sprintf("gramofon%d", time.Now().UnixNano()%1e9)
	requestPath := func(handleToken string) dbus.ObjectPath {
		return dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/request/%s/%s", sender, handleToken))
	}

	// Подписки: ответы запросов и нажатия комбинаций. Без match-правил D-Bus
	// не доставляет сигналы вовсе.
	ctxMatch, cancelMatch := context.WithTimeout(context.Background(), 30*time.Second)
	for _, iface := range []string{requestIface, portalIface} {
		if err := conn.AddMatchSignalContext(ctxMatch, dbus.WithMatchInterface(iface)); err != nil {
			cancelMatch()
			conn.Close()
			return nil, err
		}
	}
	cancelMatch()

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
					fmt.Fprintln(os.Stderr, "глобальные клавиши: ответ запроса", sig.Path, sig.Body)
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
					} else {
						fmt.Fprintln(os.Stderr, "глобальные клавиши: ответ без ожидания", sig.Path)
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

	// expect регистрирует ожидание ответа запроса ДО его отправки: ответ
	// портала приходит мгновенно, и подписка после вызова опаздывает.
	expect := func(path dbus.ObjectPath) <-chan response {
		wait := make(chan response, 1)
		mu.Lock()
		waiters[path] = wait
		mu.Unlock()
		return wait
	}
	// take дожидается ответа из зарегистрированного канала не дольше timeout.
	take := func(wait <-chan response, timeout time.Duration) (response, error) {
		select {
		case res := <-wait:
			return res, nil
		case <-time.After(timeout):
			return response{}, errors.New("портал не ответил на запрос")
		}
	}

	// CreateSession: сеанс комбинаций; ручка сеанса приходит в ответе.
	// Опций две: session_handle_token называет объект СЕАНСА, handle_token —
	// объект ЗАПРОСА; без первой портала падает на ассерте (session->token
	// != NULL) — это уже роняло xdg-desktop-portal-gnome целиком.
	sessionToken := token + "session"
	sessionWait := expect(requestPath(token))
	// Method reply может не прийти (бэкенд споткнулся — например, из-за
	// неверной идентификации приложения, когда плеер запущен не из меню):
	// результаты сеанса всё равно приходят сигналом Response, поэтому сам
	// вызов ограничен двумя секундами и его исход не важен.
	callCtx, cancelCall := context.WithTimeout(context.Background(), 2*time.Second)
	_ = obj.CallWithContext(callCtx, portalIface+".CreateSession", 0,
		map[string]dbus.Variant{
			"session_handle_token": dbus.MakeVariant(sessionToken),
			"handle_token":         dbus.MakeVariant(token),
		})
	cancelCall()
	res, err := take(sessionWait, 5*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "глобальные клавиши: ответ сеанса:", err)
		conn.Close()
		return nil, err
	}
	if res.code != 0 {
		fmt.Fprintln(os.Stderr, "глобальные клавиши: пользователь отказался, код", res.code)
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
	bindWait := expect(requestPath(bindToken))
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
	bindCtx, cancelBind := context.WithTimeout(context.Background(), 2*time.Second)
	_ = obj.CallWithContext(bindCtx, portalIface+".BindShortcuts", 0, session, units, "", map[string]dbus.Variant{"handle_token": dbus.MakeVariant(bindToken)})
	cancelBind()
	res, err = take(bindWait, grantTimeout)
	if err != nil || res.code != 0 {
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
