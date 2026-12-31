package appui

import (
	"image"
	"testing"
	"time"

	"github.com/golang-gui/goui/core/geometry"
)

// bgStyleOf: известные стили проходят, неизвестное значение и пустое — ровный.
func TestBgStyleOf(t *testing.T) {
	for _, s := range bgStyles {
		if got := bgStyleOf(s); got != s {
			t.Fatalf("bgStyleOf(%q) = %q, хочу сам стиль", s, got)
		}
	}
	if got := bgStyleOf("nope"); got != bgFlat {
		t.Fatalf("неизвестный стиль %q должен давать ровный фон, получил %q", "nope", got)
	}
}

// Жизнь: «мигалка» из трёх клеток колеблется, вымирание замечается aliveCount.
func TestLifeStepBlinker(t *testing.T) {
	const w, h = 8, 8
	cells := make([]lifeCell, w*h)
	// Горизонтальная мигалка: 0,1,2 в строке 4.
	for x := 3; x <= 5; x++ {
		cells[4*w+x].alive = true
	}
	lifeStep(cells, w, h)
	if aliveCount(cells) != 3 {
		t.Fatalf("после поколения мигалка из 3 жива как 3, стало %d", aliveCount(cells))
	}
	// Вертикальная фаза: живые в столбце 4.
	for y := 3; y <= 5; y++ {
		if !cells[y*w+4].alive {
			t.Fatalf("мигалка не повернулась: клетка (%d,4) мертва", y)
		}
	}
	// Мёртвая колония гаснет с послесвечением, но без оживания.
	lonely := make([]lifeCell, w*h)
	lonely[0] = lifeCell{alive: true, heat: 1}
	lifeStep(lonely, w, h)
	if lonely[0].alive {
		t.Error("одинокая клетка не должна выжить")
	}
	if lonely[0].heat <= 0 {
		t.Error("погибшая клетка должна оставить послесвечение")
	}
}

// lifeRadiate: радиация оживляет мёртвые клетки детерминированно — поле не
// вымирает в пепел.
func TestLifeRadiate(t *testing.T) {
	const w, h = 40, 30
	cells := make([]lifeCell, w*h)
	lifeRadiate(cells, 1)
	if aliveCount(cells) == 0 {
		t.Fatal("радиация не оживила ни одной клетки")
	}
	// Детерминированность: тот же gen — те же клетки.
	cells2 := make([]lifeCell, w*h)
	lifeRadiate(cells2, 1)
	for i := range cells {
		if cells[i].alive != cells2[i].alive {
			t.Fatalf("радиация недетерминирована в клетке %d", i)
		}
	}
	// Другое поколение — другие места.
	cells3 := make([]lifeCell, w*h)
	lifeRadiate(cells3, 2)
	same := true
	for i := range cells {
		if cells[i].alive != cells3[i].alive {
			same = false
			break
		}
	}
	if same {
		t.Error("поколения сеют одни и те же клетки")
	}
}

// drawLife рисует живые клетки в буфер: после шага с мигалкой есть непрозрачные
// пиксели.
func TestDrawLife(t *testing.T) {
	th := BuildTheme(false, "#FA9000")
	st := &backgroundState{style: bgLife, lifeW: 8, lifeH: 8}
	st.life = make([]lifeCell, 64)
	st.life[4*8+4].alive = true
	st.life[4*8+4].heat = 1
	buf := image.NewNRGBA(image.Rect(0, 0, 80, 80))
	drawLife(buf, th, st)
	if !bufOpaqueSomewhere(buf) {
		t.Fatal("живая клетка не нарисована: буфер пуст")
	}
}

// drawPortal: кольцо и рукава частиц оставляют след в буфере; кадры
// детерминированы от времени.
func TestDrawPortal(t *testing.T) {
	th := BuildTheme(false, "#FA9000")
	buf := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	drawPortal(buf, th, 3*time.Second)
	if !bufOpaqueSomewhere(buf) {
		t.Fatal("портал не нарисован: буфер пуст")
	}
	// Через секунду картинка другая — вихрь крутится.
	buf2 := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	drawPortal(buf2, th, 4*time.Second)
	same := true
	for i := range buf.Pix {
		if buf.Pix[i] != buf2.Pix[i] {
			same = false
			break
		}
	}
	if same {
		t.Error("вихрь не вращается: кадры одинаковые")
	}
}

// drawPlasma заливает весь буфер насквозь.
func TestDrawPlasma(t *testing.T) {
	th := BuildTheme(false, "#FA9000")
	buf := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	drawPlasma(buf, th, 2*time.Second)
	for i := 3; i < len(buf.Pix); i += 4 {
		if buf.Pix[i] != 255 {
			t.Fatalf("плазма прозрачна в пикселе %d: альфа %d", i/4, buf.Pix[i])
		}
	}
}

// drawSphere: точки глобуса попадают в буфер.
func TestDrawSphere(t *testing.T) {
	th := BuildTheme(true, "#FA9000")
	buf := image.NewNRGBA(image.Rect(0, 0, 120, 120))
	drawSphere(buf, th, 5*time.Second)
	if !bufOpaqueSomewhere(buf) {
		t.Fatal("сфера не нарисована: буфер пуст")
	}
}

// sampleMeta: ровный непрозрачный буфер сэмплируется в тот же цвет в любой
// точке; прозрачный буфер даёт нулевую альфу.
func TestSampleMeta(t *testing.T) {
	meta := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for i := 0; i < len(meta.Pix); i += 4 {
		meta.Pix[i], meta.Pix[i+1], meta.Pix[i+2], meta.Pix[i+3] = 200, 100, 50, 255
	}
	r, g, b, a := sampleMeta(meta, 10, 10, 4, 17.5, 9.5)
	if a < 0.999 || r < 0.78 || g < 0.38 || b < 0.19 {
		t.Fatalf("непрозрачный буфер сэмплируется мимо: r=%v g=%v b=%v a=%v", r, g, b, a)
	}
	empty := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	if _, _, _, a := sampleMeta(empty, 10, 10, 4, 5, 5); a != 0 {
		t.Fatalf("пустой буфер должен давать альфу 0, получил %v", a)
	}
}

// glassBackdrop: вне скругления панель прозрачна, внутри — непрозрачна;
// под тон панели примешивается фон.
func TestGlassBackdrop(t *testing.T) {
	th := BuildTheme(true, "#FA9000") // тёмная тема: тон панели заметно светлее фона
	size := geometry.Size{Width: 120, Height: 90}
	buf := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	glassBackdrop(buf, th, nil, 5, geometry.Point{}, size, 0)
	if alpha := buf.Pix[buf.PixOffset(0, 0)+3]; alpha != 0 {
		t.Fatalf("угол вне скругления должен быть прозрачен, альфа %d", alpha)
	}
	i := buf.PixOffset(20, 15)
	if buf.Pix[i+3] != 255 {
		t.Fatalf("центр панели должен быть непрозрачен, альфа %d", buf.Pix[i+3])
	}
	// Без мета-буфера под стеклом ровный фон: итог — тон панели поверх фона.
	bg := accentF(th.BG)
	tint := accentF(th.Panel)
	want := tint[0]*glassTint + bg[0]*0.85*(1-glassTint)
	got := float32(buf.Pix[i+0]) / 255
	if absF(got-want) > 1.5/255 {
		t.Fatalf("тон панели не примешан: канал %v, хочу %v (тон %v, фон %v)", got, want, tint[0], bg[0])
	}
}

// С вуалью (scrim) размытый фон темнее, чем без неё.
func TestGlassBackdropScrim(t *testing.T) {
	th := BuildTheme(true, "#FA9000")
	size := geometry.Size{Width: 120, Height: 90}
	meta := image.NewNRGBA(image.Rect(0, 0, 24, 18))
	for i := 0; i < len(meta.Pix); i += 4 {
		meta.Pix[i], meta.Pix[i+3] = 255, 255 // красный непрозрачный фон
	}
	without := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	glassBackdrop(without, th, meta, 4, geometry.Point{}, size, 0)
	with := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	glassBackdrop(with, th, meta, 4, geometry.Point{}, size, 0.5)
	c0 := without.Pix[without.PixOffset(20, 15)]
	c1 := with.Pix[with.PixOffset(20, 15)]
	if c1 >= c0 {
		t.Fatalf("вуаль должна затемнять красный канал: %d без вуали, %d с вуалью", c0, c1)
	}
}

func bufOpaqueSomewhere(buf *image.NRGBA) bool {
	for i := 3; i < len(buf.Pix); i += 4 {
		if buf.Pix[i] > 0 {
			return true
		}
	}
	return false
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
