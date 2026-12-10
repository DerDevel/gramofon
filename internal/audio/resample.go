package audio

import (
	"encoding/binary"
	"io"
	"math"
)

// Ресемплер на чистом Go: свёртка с оконным sinc-ядром.
//
// Каждому выходному кадру соответствует дробная позиция во входном потоке;
// выход — свёртка входа с ядром, центрированным в этой позиции. Ядро
// табулировано для rsSteps дробных сдвигов, между соседними строками таблицы
// коэффициенты интерполируются линейно. Частота среза — min(1, out/in)·rolloff,
// поэтому при понижении частоты верхние частоты не отражаются в слышимый
// диапазон.

const (
	rsHalfTaps = 32  // отсчётов ядра с каждой стороны от центра
	rsSteps    = 256 // дробных сдвигов ядра в таблице
	rsRolloff  = 0.94
)

type resampler struct {
	ratio  float64   // входных кадров на один выходной
	kern   []float32 // (rsSteps+1) строк по 2·rsHalfTaps коэффициентов
	hist   []int16   // входные кадры (стерео, чередование), начиная с кадра base
	base   int64     // глобальный индекс первого кадра в hist
	origin int64     // позиция источника первого выходного кадра после сброса
	n      int64     // выходных кадров выдано с момента origin
	carry  [4]byte   // недочитанный кадр от прошлой порции
	carryN int
	out    io.Writer
}

func newResampler(in, out int, w io.Writer) *resampler {
	r := &resampler{ratio: float64(in) / float64(out), out: w}
	r.kern = sincKernel(math.Min(1, float64(out)/float64(in)) * rsRolloff)
	return r
}

// write принимает очередную порцию входных данных: int16 LE, стерео.
func (r *resampler) write(p []byte) error {
	if r.carryN > 0 {
		c := copy(r.carry[r.carryN:], p)
		p = p[c:]
		if r.carryN+c < len(r.carry) {
			r.carryN += c
			return nil
		}
		r.append(r.carry[:])
		r.carryN = 0
	}
	whole := len(p) / 4 * 4
	if err := r.append(p[:whole]); err != nil {
		return err
	}
	if rest := len(p) - whole; rest > 0 {
		copy(r.carry[:], p[whole:])
		r.carryN = rest
	}
	return nil
}

// flush выдаёт хвост: после конца входа ядро читает тишину.
func (r *resampler) flush() error { return r.produce(true) }

func (r *resampler) reset(frame int64) {
	r.hist = r.hist[:0]
	r.base, r.origin, r.n, r.carryN = frame, frame, 0, 0
}

func (r *resampler) append(p []byte) error {
	for i := 0; i+4 <= len(p); i += 4 {
		r.hist = append(r.hist,
			int16(binary.LittleEndian.Uint16(p[i:])),
			int16(binary.LittleEndian.Uint16(p[i+2:])))
	}
	return r.produce(false)
}

func (r *resampler) produce(final bool) error {
	taps := 2 * rsHalfTaps
	limit := r.base + int64(len(r.hist)/Channels) // первый ещё не полученный кадр
	var frame [4]byte
	for {
		pos := float64(r.origin) + float64(r.n)*r.ratio
		center := int64(pos)
		// Ядро читает кадры [center-K+1, center+K]: ждём, пока они получены,
		// а в хвосте останавливаемся, когда ядро целиком ушло за конец трека.
		if final && center-(rsHalfTaps-1) >= limit || !final && center+rsHalfTaps >= limit {
			break
		}

		frac := pos - float64(center)
		q := min(int(frac*rsSteps), rsSteps-1)
		w := float32(frac*rsSteps) - float32(q)
		row0 := r.kern[q*taps:][:taps]
		row1 := r.kern[(q+1)*taps:][:taps]

		var left, right float32
		for m := 0; m < taps; m++ {
			k := row0[m] + (row1[m]-row0[m])*w
			i := (center - (rsHalfTaps - 1) + int64(m) - r.base) * Channels
			if i < 0 || int(i) >= len(r.hist) {
				continue
			}
			left += k * float32(r.hist[i])
			right += k * float32(r.hist[i+1])
		}
		binary.LittleEndian.PutUint16(frame[0:], uint16(toPCM16(left)))
		binary.LittleEndian.PutUint16(frame[2:], uint16(toPCM16(right)))
		if _, err := r.out.Write(frame[:]); err != nil {
			return err
		}
		r.n++
	}

	// Кадры левее следующей позиции ядра больше не понадобятся.
	keep := min(int64(float64(r.origin)+float64(r.n)*r.ratio)-(rsHalfTaps-1)-r.base, int64(len(r.hist)/Channels))
	if keep > 0 {
		r.hist = r.hist[:copy(r.hist, r.hist[keep*Channels:])]
		r.base += keep
	}
	return nil
}

func toPCM16(v float32) int16 {
	switch {
	case v >= 32767:
		return 32767
	case v <= -32768:
		return -32768
	}
	return int16(math.Round(float64(v)))
}

// sincKernel строит таблицу: строка q — ядро со сдвигом q/rsSteps,
// коэффициент m соответствует расстоянию (rsHalfTaps-1 + сдвиг - m) от центра.
// Каждая строка нормирована на единичное усиление постоянной составляющей.
func sincKernel(cutoff float64) []float32 {
	taps := 2 * rsHalfTaps
	kern := make([]float32, (rsSteps+1)*taps)
	for q := 0; q <= rsSteps; q++ {
		row := kern[q*taps : (q+1)*taps]
		sum := 0.0
		for m := range row {
			tau := float64(rsHalfTaps-1) + float64(q)/rsSteps - float64(m)
			x := math.Pi * cutoff * tau
			v := blackmanHarris((tau + rsHalfTaps) / (2 * rsHalfTaps))
			if math.Abs(x) > 1e-9 { // sinc(0) = 1
				v *= math.Sin(x) / x
			}
			row[m], sum = float32(v), sum+v
		}
		for m := range row {
			row[m] = float32(float64(row[m]) / sum)
		}
	}
	return kern
}

// blackmanHarris — 4-членное окно на отрезке u ∈ [0, 1].
func blackmanHarris(u float64) float64 {
	return 0.35875 - 0.48829*math.Cos(2*math.Pi*u) + 0.14128*math.Cos(4*math.Pi*u) -
		0.0066896*math.Cos(6*math.Pi*u)
}
