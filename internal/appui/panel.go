package appui

import (
	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"
)

// Колонка содержимого панели диалога. Дети идут во всю ширину и по
// естественной высоте, с равными промежутками; последний — лента — уступает,
// когда панели не хватает высоты. Штатная колонка так не умеет: весовой
// ребёнок в ней забирает и свободное место, и панель с коротким списком
// растягивалась бы на всё окно; без веса длинный список уводил бы панель
// верхом и низом за края окна, и до крайних строк было не добраться.
type panelView struct {
	ui.ViewBase[panelView]
	rows    []ui.View
	spacing float32
}

// dialogPanel собирает панель: строки через spacing, последняя — лента.
func dialogPanel(spacing float32, rows ...ui.View) *panelView {
	v := &panelView{rows: rows, spacing: spacing}
	v.Self = v
	return v
}

// panelWidget — колонка без рисовки; контейнер для строк панели.
type panelWidget struct {
	gui.WidgetBase
	lay panelLayout
}

func newPanelWidget(spacing float32) *panelWidget {
	w := &panelWidget{lay: panelLayout{spacing: spacing}}
	w.SetLayoutManager(&w.lay)
	return w
}

func (w *panelWidget) AddChild(child gui.Widget) { w.WidgetBase.AddChild(w, child) }

func (v *panelView) Mount(ctx ui.BuildContext) gui.Widget {
	w := newPanelWidget(v.spacing)
	ctx.SetState(w) // сам виджет — цель, в которую сборка ставит строки
	return w
}

func (v *panelView) Update(ctx ui.BuildContext, _ gui.Widget) {
	ctx.UpdateChildren(ctx.State().(*panelWidget), v.rows)
}

func (*panelView) Unmount(ui.BuildContext, gui.Widget) {}

// panelLayout — раскладка колонки: естественные высоты детей запоминаются при
// измерении и пересчитываются при раскладке, если ширина изменилась.
type panelLayout struct {
	spacing float32
	width   float32 // ширина, при которой измерены высоты
	heights []float32
}

// natural — высоты детей при ширине width: каждый мерится при своей ширине
// и без предела высоты.
func (l *panelLayout) natural(children []layout.Child, width float32) []float32 {
	heights := make([]float32, len(children))
	for i, child := range children {
		heights[i] = child.Measure(layout.Constraint{
			Min: geometry.Size{Width: width},
			Max: geometry.Size{Width: width, Height: layout.Inf},
		}).Height
	}
	return heights
}

func (l *panelLayout) total(heights []float32) (total float32) {
	for _, h := range heights {
		total += h
	}
	return total + l.spacing*float32(max(0, len(heights)-1))
}

func (l *panelLayout) Measure(children []layout.Child, c layout.Constraint) layout.Measurement {
	width := c.Max.Width
	if width >= layout.Inf {
		width = c.Min.Width
	}
	l.width, l.heights = width, l.natural(children, width)
	return layout.Measured(c.Clamp(geometry.Size{Width: width, Height: l.total(l.heights)}))
}

func (l *panelLayout) Arrange(children []layout.Child, rect geometry.Rectangle) {
	heights := l.heights
	if len(heights) != len(children) || l.width != rect.Width {
		heights = l.natural(children, rect.Width)
	}
	heights = append([]float32(nil), heights...)
	// Не хватило места — уступает последний: лента прокручивается, а шапка
	// панели с заголовком и полем остаётся на месте.
	if extra := l.total(heights) - rect.Height; extra > 0 && len(heights) > 0 {
		heights[len(heights)-1] = max(0, heights[len(heights)-1]-extra)
	}
	y := rect.Y
	for i, child := range children {
		// Последний замер — при окончательной высоте: ScrollView рассчитывает
		// полосу прокрутки по измерению, и отданная высота должна дойти до
		// него до раскладки, иначе полоса остаётся длиннее ленты.
		size := geometry.Size{Width: rect.Width, Height: heights[i]}
		child.Measure(layout.Tight(size))
		child.Arrange(geometry.Rectangle{Pos: geometry.Point{X: rect.X, Y: y}, Size: size})
		y += heights[i] + l.spacing
	}
}
