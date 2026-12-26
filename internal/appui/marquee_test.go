package appui

import (
	"math"
	"testing"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/layout"
)

// marqueeChild — строка текста заданного размера: раскладке больше ничего
// о подписи знать не нужно.
type marqueeChild struct {
	size geometry.Size
	rect geometry.Rectangle
}

func (c *marqueeChild) Measure(constraint layout.Constraint) layout.Measurement {
	return layout.Measured(constraint.Clamp(c.size))
}

func (c *marqueeChild) Arrange(rect geometry.Rectangle) { c.rect = rect }
func (*marqueeChild) MainWeight() float32               { return 0 }

func TestMarqueeLayout(t *testing.T) {
	long := &marqueeChild{size: geometry.Size{Width: 300, Height: 22}}
	short := &marqueeChild{size: geometry.Size{Width: 100, Height: 17}}
	blank := &marqueeChild{size: geometry.Size{Width: 40, Height: 17}}
	children := []layout.Child{long, short, blank}
	lay := &marqueeLayout{blank: []bool{false, false, true}}

	// Без предела ширины (первый проход линейной раскладки) окно — по
	// содержимому: самая широкая строка и высота без пустой строки.
	if m := lay.Measure(children, layout.Unbounded()); m.Width != 300 || m.Height != 22+marqueeGap+17 {
		t.Fatalf("Measure(unbounded) = %v × %v, хочу 300 × %v", m.Width, m.Height, 22+marqueeGap+17)
	}
	// В ряду окно занимает всю отведённую ширину.
	if m := lay.Measure(children, layout.Tight(geometry.Size{Width: 200, Height: 41})); m.Width != 200 {
		t.Fatalf("Measure(tight 200) шириной %v, хочу 200", m.Width)
	}
	lay.Arrange(children, geometry.Rectangle{Pos: geometry.Point{X: 10, Y: 20}, Size: geometry.Size{Width: 200, Height: 41}})
	if long.rect.X != 10 || short.rect.X != 10 || blank.rect.Height != 0 {
		t.Fatalf("без сдвига: длинная %v, короткая %v, пустая %v", long.rect, short.rect, blank.rect)
	}
	if long.rect.Y != 20 || short.rect.Y != 20+22+marqueeGap {
		t.Fatalf("строки стоят не друг под другом: %v и %v", long.rect, short.rect)
	}

	// Ехать нужно на ширину не поместившейся части самой длинной строки.
	if travel := lay.travel(); travel != 100 {
		t.Fatalf("travel = %v, хочу 100", travel)
	}
	// Сдвиг общей, но короткая строка стоит на месте: ей есть куда ехать,
	// только если она сама не поместилась.
	lay.scroll(60)
	lay.Arrange(children, geometry.Rectangle{Pos: geometry.Point{X: 10, Y: 20}, Size: geometry.Size{Width: 200, Height: 41}})
	if long.rect.X != -50 || short.rect.X != 10 {
		t.Fatalf("сдвиг 60: длинная %v, короткая %v", long.rect, short.rect)
	}
	// Сдвиг дальше конца текста не уводит: виден последний знак.
	lay.scroll(150)
	lay.Arrange(children, geometry.Rectangle{Pos: geometry.Point{X: 10, Y: 20}, Size: geometry.Size{Width: 200, Height: 41}})
	if long.rect.X != -90 {
		t.Fatalf("сдвиг 150: длинная %v, хочу X = -90", long.rect)
	}
	if !lay.scroll(0) || lay.scroll(0) {
		t.Error("scroll сообщает об изменении только когда сдвиг действительно изменился")
	}
}

func TestMarqueeOffset(t *testing.T) {
	const travel = 80.0 // пикселей: четыре секунды хода
	run := time.Duration(travel / marqueeSpeed * float32(time.Second))
	if run != 2*time.Second {
		t.Fatalf("ход %v, хочу 2 с", run)
	}
	cases := []struct {
		after time.Duration
		want  float32
		done  bool
	}{
		{0, 0, false},
		{marqueeDelay - time.Millisecond, 0, false}, // текст сначала читается с начала
		{marqueeDelay + 500*time.Millisecond, 20, false},
		{marqueeDelay + run, 80, false},
		{marqueeDelay + run + marqueeHold - time.Millisecond, 80, false}, // в конце текст стоит
		{marqueeDelay + run + marqueeHold, 0, true},                      // цикл окончен
	}
	for _, c := range cases {
		got, done := marqueeOffset(c.after, travel)
		if math.Abs(float64(got-c.want)) > 0.01 || done != c.done {
			t.Errorf("marqueeOffset(%v) = %v, %v; хочу %v, %v", c.after, got, done, c.want, c.done)
		}
	}
	// Короткий сдвиг — короткий цикл, но паузы те же.
	if got, _ := marqueeOffset(marqueeDelay+250*time.Millisecond, 10); got != 10 {
		t.Errorf("десять пикселей проходят за четверть секунды, получено %v", got)
	}
}
