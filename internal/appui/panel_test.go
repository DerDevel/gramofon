package appui

import (
	"testing"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/layout"
)

// panelChild — строка панели, которая при любой ширине занимает height.
type panelChild struct {
	height float32
	rect   geometry.Rectangle
}

func (c *panelChild) Measure(constraint layout.Constraint) layout.Measurement {
	return layout.Measured(geometry.Size{Width: constraint.Max.Width, Height: c.height})
}

func (c *panelChild) Arrange(rect geometry.Rectangle) { c.rect = rect }
func (*panelChild) MainWeight() float32               { return 0 }

func TestPanelLayout(t *testing.T) {
	head, list := &panelChild{height: 40}, &panelChild{height: 300}
	children := []layout.Child{head, list}
	lay := &panelLayout{spacing: 8}

	// Место есть: панель по содержимому, лента целиком.
	if m := lay.Measure(children, layout.Loose(geometry.Size{Width: 420, Height: 700})); m.Height != 40+8+300 {
		t.Fatalf("Measure = высота %v, хочу 348", m.Height)
	}
	lay.Arrange(children, geometry.Rectangle{Size: geometry.Size{Width: 420, Height: 348}})
	if head.rect.Height != 40 || list.rect.Height != 300 || list.rect.Y != 48 {
		t.Fatalf("без уступки: шапка %v, лента %v", head.rect, list.rect)
	}

	// Места нет: уступает только лента, шапка стоит на месте.
	lay.Arrange(children, geometry.Rectangle{Size: geometry.Size{Width: 420, Height: 250}})
	if head.rect.Height != 40 || list.rect.Height != 250-40-8 || list.rect.Width != 420 {
		t.Fatalf("с уступкой: шапка %v, лента %v", head.rect, list.rect)
	}

	// Измеренные высоты пересчитываются, если ширина панели изменилась:
	// строка могла переехать на другую строку.
	lay.Arrange(children, geometry.Rectangle{Size: geometry.Size{Width: 380, Height: 250}})
	if list.rect.Width != 380 {
		t.Fatalf("после смены ширины лента %v, хочу ширину 380", list.rect)
	}

	// Одна строка уступает сама — до нуля, но не ниже.
	only := []layout.Child{&panelChild{height: 300}}
	lay.Arrange(only, geometry.Rectangle{Size: geometry.Size{Width: 420, Height: 120}})
	if only[0].(*panelChild).rect.Height != 120 {
		t.Fatalf("одиночная строка %v, хочу высоту 120", only[0].(*panelChild).rect)
	}
}
