package appui

import (
	"math"
	"time"

	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/ui"
)

// Анимации короткие и с замедлением к концу: интерфейс отвечает сразу, но
// движение выглядит мягким. GOUI не даёт прозрачности целым поддеревьям,
// поэтому «плавность» там, где приложение рисует само (вуаль, полосы), и в
// положениях (диалог, уведомление).
const (
	frame          = 16 * time.Millisecond
	sliderFrame    = 80 * time.Millisecond // полоса позиции: см. repaint
	dialogDuration = 180 * time.Millisecond
	toastDuration  = 220 * time.Millisecond
	toastHold      = 4 * time.Second
)

// repaint перерисовывает виджет каждые every, пока active() истинно.
//
// Полоса позиции — единственный виджет, который перерисовывается всё время
// воспроизведения. Каждый кадр она стоила пятой части ядра процессора —
// ради движения в два-три пикселя в секунду; sliderFrame даёт двенадцать
// перерисовок в секунду, и шаг заметен лишь у секундных фрагментов.
func (a *App) repaint(w gui.Widget, every time.Duration, active func() bool) (stop func()) {
	return a.app.TickFunc(every, func() {
		if active() {
			w.RequestPaint()
		}
	}).Stop
}

// tween ведёт значение от 0 к 1 за duration и на каждом кадре отдаёт его
// в set — с замедлением к концу. Начальное значение ставится сразу: иначе
// до первого кадра (16 мс) успевает нарисоваться конечное состояние.
// Вызывать в потоке интерфейса.
func (a *App) tween(duration time.Duration, set func(p float64)) (stop func()) {
	set(0)
	start := time.Now()
	var timer *ui.Timer
	timer = a.app.TickFunc(frame, func() {
		t := min(float64(time.Since(start))/float64(duration), 1)
		set(easeOut(t))
		if t >= 1 {
			timer.Stop()
		}
	})
	return timer.Stop
}

// animate запускает анимацию в слот: прежняя из этого слота останавливается.
func (a *App) animate(slot *func(), duration time.Duration, set func(float64)) {
	if *slot != nil {
		(*slot)()
	}
	*slot = a.tween(duration, set)
}

func easeOut(t float64) float64 { return 1 - math.Pow(1-t, 3) }

// showDialog открывает панель поверх экрана и плавно её проявляет: вуаль
// темнеет, панель выезжает чуть снизу. Смена одной панели на другую (меню →
// плейлисты) проходит без анимации.
func (a *App) showDialog(d dialog) {
	first := a.dialog.Peek().Kind == ""
	a.dialog.Set(d)
	if !first || d.Kind == "" {
		return
	}
	a.animate(&a.stopDialogAnim, dialogDuration, func(p float64) { a.dialogAnim.Set(p) })
}

// closeDialog закрывает верхнюю панель. Если открытое меню было вызвано из
// очереди, «закрыть» возвращает пользователя в очередь, а не на пустой экран.
func (a *App) closeDialog() {
	a.hotkeyCapture = "" // окно захвата закрыто — действие больше не ждём
	if a.menuBack != nil {
		back := *a.menuBack
		a.menuBack = nil
		a.dialog.Set(back)
		return
	}
	a.dialog.Set(dialog{})
}

// showToast показывает уведомление: оно въезжает снизу, висит и уезжает.
func (a *App) showToast(text string) {
	a.animate(&a.stopToast, toastDuration, func(p float64) { a.toastAnim.Set(p) })
	a.toast.Set(text)
	a.app.TimeoutFunc(toastHold, func() {
		if a.toast.Peek() != text {
			return
		}
		a.animate(&a.stopToast, toastDuration, func(p float64) { a.toastAnim.Set(1 - p) })
		a.app.TimeoutFunc(toastDuration, func() {
			if a.toast.Peek() == text {
				a.toast.Set("")
			}
		})
	})
}
