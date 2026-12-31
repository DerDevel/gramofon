package appui

import (
	"image"
	"math"
	"time"

	"github.com/golang-gui/goui/core/geometry"
)

// Стили живого фона: метаболлы, жизнь (клеточный автомат), портал (вихрь
// частиц), плазма (текучее цветовое поле), сфера (вращающийся глобус точек).
// Все рисуются в низком разрешении и растягиваются билинейно — мягкое свечение
// без настоящих фильтров. Стеклянные панели сэмплируют этот же буфер — блюр
// под ними получается сам собой.

// Список стилей для чипов настройки (порядок = порядок чипов).
var bgStyles = []string{bgFlat, bgMeta, bgLife, bgPortal, bgPlasma, bgSphere}

const (
	bgFlat   = "" // ровный фон
	bgMeta   = "metaballs"
	bgLife   = "life"
	bgPortal = "portal"
	bgPlasma = "plasma"
	bgSphere = "sphere"

	// lifeFrame — шаг поколения клетки: жизни не нужна скорость кадра.
	lifeFrame = 160 * time.Millisecond
)

// bgScale — во сколько раз буфер стиля грубее окна.
func bgScale(style string) float32 {
	switch style {
	case bgMeta:
		return metaballsScale
	case bgLife:
		return 5 // буфер мельче сетки: клетки рисуются мягкими пятнами, а не квадратами
	case bgPortal:
		return 3 // частицы рисуются точками, точность нужна
	case bgPlasma:
		return 5
	case bgSphere:
		return 3
	}
	return 5
}

// bgStyleOf — активный стиль из настройки: неизвестное значение — ровный фон
// (старые файлы настроек и вправо-случайные строки не должны ломать фон).
func bgStyleOf(v string) string {
	for _, s := range bgStyles {
		if v == s {
			return v
		}
	}
	return bgFlat
}

// backgroundState — состояние анимации стиля: сетка жизни живёт между
// кадрами; прочие стили без состояния, только от времени.
type backgroundState struct {
	style    string
	life     []lifeCell
	lifeW    int
	lifeH    int
	lifeLast time.Time // момент последнего поколения жизни
	gen      int       // поколений с пересева — для разнообразия засева
}

type lifeCell struct {
	alive bool
	heat  float32 // свечение: 1 — родилась, угасает после смерти
	age   int     // поколений с рождения: новорождённая — цвет акцента
}

// bgStateFor — состояние стиля; смена стиля или размера окна сбрасывает его.
func (w *backgroundWidget) bgStateFor(style string, win geometry.Size) *backgroundState {
	// Сетка жизни живёт в клетках окна/12 (буфер стиля мельче — win/5).
	gw, gh := max(int(win.Width/12), 8), max(int(win.Height/12), 6)
	if w.st != nil && w.st.style == style && w.st.lifeW == gw && w.st.lifeH == gh {
		return w.st
	}
	st := &backgroundState{style: style}
	switch style {
	case bgLife:
		st.lifeW, st.lifeH = gw, gh
		st.life = make([]lifeCell, st.lifeW*st.lifeH)
		seedLife(st.life, st.lifeW, st.lifeH, 0)
		st.lifeLast = time.Now()
	}
	w.st = st
	return st
}

func frac01(x float64) float64 { return x - math.Floor(x) }

// seedLife — засев всего поля: около восьмой части клеток жива. Дальше жизнь
// кипит сама, а вымирание в «пепел» не даёт наступить радиации.
func seedLife(cells []lifeCell, w, h, gen int) {
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			n := uint64(x+1)*73856093 ^ uint64(y+1)*19349663 ^ uint64(gen+1)*83492791
			if n%100 < 12 {
				cells[y*w+x] = lifeCell{alive: true, heat: 1}
			}
		}
	}
}

// lifeRadiate — фоновая радиация: несколько мёртвых клеток оживает каждое
// поколение, поэтому поле не застывает в пепел и не вымирает — жизнь кипит
// по всему окну без пересевов.
func lifeRadiate(cells []lifeCell, gen int) {
	n := len(cells)/1500 + 2
	for k := 0; k < n; k++ {
		h := uint64(gen)*917625191 ^ uint64(k+1)*312499999
		i := int(h % uint64(len(cells)))
		if !cells[i].alive {
			cells[i] = lifeCell{alive: true, heat: 0.15} // мягкое разгорание
		}
	}
}

// aliveCount — живые клетки поля.
func aliveCount(cells []lifeCell) int {
	n := 0
	for i := range cells {
		if cells[i].alive {
			n++
		}
	}
	return n
}

// lifeStep — поколение Конвея (B3/S23) с послесвечением: выжившие остывают к
// цвету старости, умершие гаснут.
func lifeStep(cells []lifeCell, w, h int) {
	next := make([]lifeCell, len(cells))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			n := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx, ny := (x+dx+w)%w, (y+dy+h)%h
					if cells[ny*w+nx].alive {
						n++
					}
				}
			}
			c := cells[i]
			switch {
			case c.alive && (n == 2 || n == 3):
				// Тепло выжившей несётся дальше: разгорание ведёт рисовка
				// на каждом кадре (heat easing в backgroundWidget.Paint).
				next[i] = lifeCell{alive: true, heat: c.heat, age: c.age + 1}
			case !c.alive && n == 3:
				// Новорожденная начинается с нулевого тепла — клетка мягко
				// разгорается, а не вспыхивает.
				next[i] = lifeCell{alive: true}
			default:
				if c.heat > 0.01 {
					// Тепло умершей несётся дальше: гашение ведёт рисовка
					// на каждом кадре — послесвечение тает плавно.
					next[i] = lifeCell{heat: c.heat}
				}
			}
		}
	}
	copy(cells, next)
}

// drawLife рисует сетку жизни в буфер: живая ячейка — мягкая плашка с теплом
// по возрасту, мёртвая — послесвечение. Буфер к этому моменту чист.
func drawLife(buf *image.NRGBA, t Theme, st *backgroundState) {
	bounds := buf.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	cw, ch := float64(w)/float64(st.lifeW), float64(h)/float64(st.lifeH)
	newborn := accentF(t.Accent)
	aged := accentF(mix(t.Accent, t.Text, 0.55))
	trail := accentF(mix(t.Accent, t.BG, 0.6))
	for i := range st.life {
		c := st.life[i]
		if c.heat <= 0.03 {
			continue
		}
		cx := float64(i%st.lifeW)*cw + cw/2
		cy := float64(i/st.lifeW)*ch + ch/2
		col := trail
		if c.alive {
			k := float32(math.Min(float64(c.age)/10, 1))
			col = [3]float32{
				newborn[0]*(1-k) + aged[0]*k,
				newborn[1]*(1-k) + aged[1]*k,
				newborn[2]*(1-k) + aged[2]*k,
			}
		}
		a := clamp01(c.heat) * 0.55 // свет складывается: насыщенность набирается наложением
		stampLight(buf, bounds, float32(cx), float32(cy), float32(math.Min(cw, ch))*0.95, col, a)
	}
}

// stampLight — мягкое пятно СВЕТА: каналы складываются, альфа растёт.
// Печать «поверх» не годится — тусклая дальняя точка, лёгшая на яркую,
// оставляла тёмную каёмку и пятна; свет должен накапливаться.
func stampLight(buf *image.NRGBA, bounds image.Rectangle, cx, cy, r float32, col [3]float32, a float32) {
	x0 := max(int(cx-r-1), bounds.Min.X)
	x1 := min(int(cx+r+1), bounds.Max.X)
	y0 := max(int(cy-r-1), bounds.Min.Y)
	y1 := min(int(cy+r+1), bounds.Max.Y)
	rr := r * r
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dx := float32(px) + 0.5 - cx
			dy := float32(py) + 0.5 - cy
			k := clamp01(1 - (dx*dx+dy*dy)/rr)
			if k <= 0 {
				continue
			}
			i := buf.PixOffset(px, py)
			na := clamp01(a * (0.35 + 0.65*k))
			buf.Pix[i+0] = byte(clamp01(float32(buf.Pix[i+0])/255+col[0]*na) * 255)
			buf.Pix[i+1] = byte(clamp01(float32(buf.Pix[i+1])/255+col[1]*na) * 255)
			buf.Pix[i+2] = byte(clamp01(float32(buf.Pix[i+2])/255+col[2]*na) * 255)
			buf.Pix[i+3] = byte(clamp01(max(float32(buf.Pix[i+3])/255, na)) * 255)
		}
	}
}

// drawPortal — вихрь на всё окно: три рукава частиц закручиваются к центру
// (внутри крутится быстрее — рукав заматывается), у ядра мягкое свечение.
// Эллипс растянут на всё окно, углы тоже в рукавах. Без состояния: позицией
// частицы правит только время.
func drawPortal(buf *image.NRGBA, t Theme, elapsed time.Duration) {
	bounds := buf.Bounds()
	w, h := float64(bounds.Dx()), float64(bounds.Dy())
	cx, cy := w/2, h/2
	rx, ry := w*0.55, h*0.55
	s := elapsed.Seconds()
	// Ядро портала: мягкое свечение в центре.
	for k := 0; k < 3; k++ {
		stampLight(buf, bounds, float32(cx), float32(cy), float32(rx*0.22+float64(k)*8),
			accentF(mix(t.Accent, t.Text, 0.2)), 0.08+0.04*float32(k))
	}
	for i := 0; i < 200; i++ {
		f := frac01(float64(i) * 0.618) // 0…1, сгущение к центру квадратом
		r := 0.08 + 0.92*f*f
		arm := float64(i%3) * 2.0944      // три рукава
		a := arm + f*4.5 - s*(1.5-0.75*f) // рукав со временем заматывается
		x := cx + math.Cos(a)*r*rx
		y := cy + math.Sin(a)*r*ry
		col := accentF(mix(t.Accent, t.Text, float64(i%3)*0.3))
		stampLight(buf, bounds, float32(x), float32(y), 4.5, col, float32(0.2+0.5*(1-f)))
	}
}

// drawPlasma — текучее цветовое поле с доменным искажением: координаты поля
// сдвигаются другим полем, и узоры плывут непредсказуемыми вихрями, а не
// правильными волнами; пять несоизмеримых гармоник добавляют хаос. Цвет —
// скользящее смешение фона с приглушённым акцентом, волны чуть заметнее фона,
// чтобы текст поверх читался. Заполняет весь буфер насквозь, чистить не нужно.
func drawPlasma(buf *image.NRGBA, t Theme, elapsed time.Duration) {
	bounds := buf.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	s := elapsed.Seconds()
	lo := accentF(t.BG)
	hi := accentF(mix(t.Accent, t.Text, 0.18))
	// Поле значения 0…1: сумма пяти синусоид в float по интерполированной
	// таблице — квантованная таблица uint8 давала ступени на изолиниях.
	v := make([]float32, w*h)
	sf := float32(s)
	for py := 0; py < h; py++ {
		y := float32(py)
		for px := 0; px < w; px++ {
			x := float32(px)
			// Доменное искажение: сами координаты гуляют двумя полями со
			// своими скоростями — узоры закручиваются и перестраиваются.
			x2 := x + sinAt(y*0.071+sf*0.5)*42 + sinAt((x+y)*0.043-sf*0.35)*28
			y2 := y + sinAt(x*0.083-sf*0.4)*42 + sinAt((x-y)*0.049+sf*0.55)*28
			sum := sinAt(x2*0.11+sf*1.3) + sinAt(y2*0.13+sf*0.9) +
				sinAt((x2+y2)*0.05-sf*0.6) + sinAt((x2-y2)*0.061+sf*0.7) +
				sinAt(float32(math.Hypot(float64(x2-float32(w)/2), float64(y2-float32(h)/2)))*0.09+sf*1.1)
			v[py*w+px] = 0.5 + 0.1*sum // пять гармоник: сумма в −5…5
		}
	}
	// Два прохода бокса по полю значения: изолинии становятся мягкими
	// переходами шириной в пару ячеек буфера — без ступеней грубой сетки
	// (DrawImage тянет битмап без фильтрации).
	v = blurField(v, w, h)
	v = blurField(v, w, h)
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			k := 0.06 + 0.30*clamp01(v[py*w+px])
			i := buf.PixOffset(px, py)
			buf.Pix[i+0] = byte(clamp01(lo[0]*(1-k)+hi[0]*k) * 255)
			buf.Pix[i+1] = byte(clamp01(lo[1]*(1-k)+hi[1]*k) * 255)
			buf.Pix[i+2] = byte(clamp01(lo[2]*(1-k)+hi[2]*k) * 255)
			buf.Pix[i+3] = 255
		}
	}
}

// sinTable — плотная float-таблица синуса: плазма без тригонометрии на пиксель
// и без квантования в 256 уровней.
var sinTable [4096]float32

func init() {
	for i := range sinTable {
		sinTable[i] = float32(math.Sin(float64(i) / float64(len(sinTable)) * 2 * math.Pi))
	}
}

// sinAt — синус с линейной интерполяцией таблицы; x в радианах.
func sinAt(x float32) float32 {
	f := x * float32(len(sinTable)) / (2 * math.Pi)
	i := int(math.Floor(float64(f)))
	d := float32(f) - float32(i)
	return sinTable[i&(len(sinTable)-1)]*(1-d) + sinTable[(i+1)&(len(sinTable)-1)]*d
}

// blurField — один проход бокса 3×3 по полю значения (края зажаты).
func blurField(src []float32, w, h int) []float32 {
	dst := make([]float32, len(src))
	for py := 0; py < h; py++ {
		y0, y1 := max(py-1, 0), min(py+1, h-1)
		for px := 0; px < w; px++ {
			x0, x1 := max(px-1, 0), min(px+1, w-1)
			sum := float32(0)
			for yy := y0; yy <= y1; yy++ {
				row := yy * w
				sum += src[row+x0] + src[row+px] + src[row+x1]
			}
			dst[py*w+px] = sum / float32((y1-y0+1)*3)
		}
	}
	return dst
}

// drawSphere — вращающийся глобус из точек: сфера Фибоначчи в круге почти на
// всю высоту окна (лимб виден), поворот вокруг наклонной оси. Контраст
// глубины квадратичный: передние точки крупные и яркие, задние тают в фоне —
// иначе глобус читается плоскими обоями в точку.
func drawSphere(buf *image.NRGBA, t Theme, elapsed time.Duration) {
	bounds := buf.Bounds()
	w, h := float64(bounds.Dx()), float64(bounds.Dy())
	cx, cy := w/2, h/2
	r := math.Min(w, h) * 0.44
	s := elapsed.Seconds()
	const n = 420
	const tilt = 0.42
	ca, sa := math.Cos(s*0.4), math.Sin(s*0.4)
	ct, st_ := math.Cos(tilt), math.Sin(tilt)
	for i := 0; i < n; i++ {
		// Сфера Фибоначчи: равномерное покрытие без скучиваний.
		z := 1 - 2*float64(i)/float64(n-1)
		rxy := math.Sqrt(max(0, 1-z*z))
		phi := float64(i) * math.Pi * (3 - math.Sqrt(5))
		x, y := math.Cos(phi)*rxy, math.Sin(phi)*rxy
		// Наклон оси, затем вращение вокруг вертикали.
		y2 := y*ct - z*st_
		z2 := y*st_ + z*ct
		x2 := x*ca + z2*sa
		zb := -x*sa + z2*ca
		depth := (zb + 1) / 2 // 0 — дальняя, 1 — ближняя
		col := accentF(mix(t.Accent, t.BG, (1-depth)*0.5))
		stampLight(buf, bounds, float32(cx+x2*r), float32(cy+y2*r), float32(2+depth*5.5),
			col, float32(0.10+0.65*depth*depth))
	}
	// Свечение в ядре глобуса.
	stampLight(buf, bounds, float32(cx), float32(cy), float32(r*0.45), accentF(t.Accent), 0.05)
}
