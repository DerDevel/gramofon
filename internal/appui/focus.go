package appui

import (
	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/platform/events"
)

// Правило фокуса в плеере: пробел — всегда пауза, кроме случая, когда
// печатают в поле. Поэтому кнопки и строки не забирают фокус по щелчку мыши
// (plainButton), а щелчок вне поля ввода фокус с него снимает — этим и занимается
// focusGuard. С клавиатуры всё как обычно: Tab доходит до кнопки, Enter или
// пробел её нажимают.
type focusGuard struct {
	gui.EventControllerBase
	app  *App
	root gui.Widget // корень содержимого, к которому подключён контроллер
}

func newFocusGuard(a *App, root gui.Widget) *focusGuard {
	return &focusGuard{EventControllerBase: gui.NewEventControllerBase(gui.PhaseCapture), app: a, root: root}
}

// HandleEvent работает на фазе перехвата — раньше цели щелчка. GOUI уже успел
// навести фокус по нажатию, так что видно, осталось ли оно в поле ввода.
func (g *focusGuard) HandleEvent(ctx gui.EventContext) {
	press, ok := ctx.Event().(events.PointerEvent)
	if !ok || press.EventType != events.PointerDown {
		return
	}
	win := g.app.app.FindWindow("main")
	if win == nil {
		return
	}
	field, ok := win.FocusedWidget().(*gui.TextInput)
	if !ok {
		return
	}
	pos, _ := ctx.Position() // в координатах корня содержимого
	if r := rectIn(field, g.root); pos.X >= r.X && pos.Y >= r.Y && pos.X < r.X+r.Width && pos.Y < r.Y+r.Height {
		return // щелчок по самому полю
	}
	win.SetFocusedWidget(nil)
}

// rectIn — положение виджета в координатах предка root: прямоугольники
// виджетов заданы относительно родителя, их нужно просуммировать по цепочке.
func rectIn(w, root gui.Widget) geometry.Rectangle {
	out := w.Rect()
	for w = w.Parent(); w != nil && w != root; w = w.Parent() {
		out.X += w.Rect().X
		out.Y += w.Rect().Y
	}
	return out
}

// attachFocusGuard подключает сторож к корню содержимого. Вызывается после
// отрисовки пересобранного окна — когда дерево виджетов уже существует.
func (a *App) attachFocusGuard() {
	root := a.app.FindWidget("main", shellID)
	if root == nil || root == a.guarded {
		return
	}
	a.guarded = root
	root.AddEventController(newFocusGuard(a, root))
}
