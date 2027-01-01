package loudness

import (
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gramofon/internal/audio"
)

// Притихший поток: выборки на четверть полной шкалы.
type quietStream struct {
	data []byte
	off  int
}

// wav оборачивает выборки int16 LE в WAV-контейнер: декодеры открывают
// только настоящие форматы.
func wav(samples []byte) []byte {
	out := make([]byte, 44+len(samples))
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+len(samples)))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:], 2) // стерео
	binary.LittleEndian.PutUint32(out[24:], audio.SampleRate)
	binary.LittleEndian.PutUint32(out[28:], audio.SampleRate*4)
	binary.LittleEndian.PutUint16(out[32:], 4)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(len(samples)))
	copy(out[44:], samples)
	return out
}

func newQuietStream(seconds int, level float64) *quietStream {
	q := &quietStream{}
	frame := make([]byte, 4) // int16 LE × 2 канала
	amp := level * 32768
	for n := range seconds * audio.SampleRate {
		sample := int16(amp * math.Sin(2*math.Pi*440*float64(n)/float64(audio.SampleRate)))
		binary.LittleEndian.PutUint16(frame[0:], uint16(sample))
		binary.LittleEndian.PutUint16(frame[2:], uint16(sample))
		q.data = append(q.data, frame...)
	}
	return q
}

func (s *quietStream) Read(p []byte) (int, error) {
	if s.off >= len(s.data) {
		return 0, io.EOF
	}
	n := copy(p, s.data[s.off:])
	s.off += n
	return n, nil
}

func (s *quietStream) Seek(time.Duration) error { return nil }
func (s *quietStream) Len() time.Duration       { return 0 }
func (s *quietStream) Close() error             { return nil }

// byteReader — читатель для audio.Open: готовый поток байт.
type byteReader struct {
	data []byte
	off  int64
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.off >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += int64(n)
	return n, nil
}
func (r *byteReader) Seek(off int64, _ int) (int64, error) { r.off = off; return off, nil }
func (r *byteReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[off:])
	return n, nil
}
func (r *byteReader) Size() int64           { return int64(len(r.data)) }
func (r *byteReader) Done() <-chan struct{} { return finishedShared }
func (r *byteReader) Err() error            { return nil }
func (r *byteReader) Close() error          { return nil }

var finishedShared = func() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

// AnalyzeMetrics: тихий поток получает подъём, оглушённый — ослабление,
// а клиппинга ни в одном случае нет.
func TestAnalyzeBounds(t *testing.T) {
	quiet := newQuietStream(2, 0.05) // RMS ≈ −29 dBFS
	loud := newQuietStream(2, 0.9)   // RMS ≈ −3 dBFS
	gainQuiet, err := Analyze(&byteReader{data: wav(quiet.data)}, 0)
	if err != nil {
		t.Fatalf("тихий: %v", err)
	}
	gainLoud, err := Analyze(&byteReader{data: wav(loud.data)}, 0)
	if err != nil {
		t.Fatalf("оглушённый: %v", err)
	}
	if gainQuiet <= 1 || gainQuiet > maxGain {
		t.Errorf("тихому нужен подъём в пределах %v, а не %v", maxGain, gainQuiet)
	}
	if gainLoud >= 1 || gainLoud < minGain {
		t.Errorf("оглушённому нужно ослабление не ниже %v, а не %v", minGain, gainLoud)
	}
	// Пик тихого после подъёма не должен вылезти за 0..32767 с клиппингом.
	scaled := newQuietStream(1, 0.05)
	for i := 0; i+1 < len(scaled.data); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(scaled.data[i:]))) * gainQuiet
		if v > 32767*peakHead+1 {
			t.Fatalf("после подъёма пик уходит в клиппинг: %v", v)
		}
	}
}

// TestGainScale: обёртка умножает выборки, выключенный магазин — нет.
func TestGainScale(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "loudness.json"))
	s.put("d1", 0.5)
	at := func(gain float64) int16 { // выборка №25 потока с данным множителем
		src := newQuietStream(1, 0.5)
		wrapped := s.Wrap(src, "d1")
		buf := make([]byte, 4*26)
		if _, err := io.ReadFull(wrapped, buf); err != nil {
			t.Fatalf("чтение: %v", err)
		}
		_ = gain
		return int16(binary.LittleEndian.Uint16(buf[25*4:]))
	}
	wantPhase := math.Sin(2 * math.Pi * 440 * 25 / float64(audio.SampleRate))
	want := int16(0.5 * 32768 * wantPhase * 0.5)
	if got := at(0.5); abs(float64(got)-float64(want)) > 8 {
		t.Errorf("выборка после гейна %d, ожидалась ≈%d", got, want)
	}
	// Выключили — тот же поток отдаёт как есть.
	s.SetEnabled(false)
	wantPlain := int16(0.5 * 32768 * wantPhase)
	if got := at(1); abs(float64(got)-float64(wantPlain)) > 8 {
		t.Errorf("при выключенной нормализации выборка %d, ожидалась ≈%d", got, wantPlain)
	}
}

// Неизмеренный трек играет как есть: отсутствующий множитель — не тишина,
// а единица. Иначе ручной переход к ещё не измеренному треку (готовление не
// успело) молчал бы до конца измерения — несколько секунд.
func TestUnmeasuredGainIsUnity(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "loudness.json"))
	at := func(id string) int16 {
		wrapped := s.Wrap(newQuietStream(1, 0.5), id)
		buf := make([]byte, 4*26)
		if _, err := io.ReadFull(wrapped, buf); err != nil {
			t.Fatalf("чтение: %v", err)
		}
		return int16(binary.LittleEndian.Uint16(buf[25*4:]))
	}
	want := int16(0.5 * 32768 * math.Sin(2*math.Pi*440*25/float64(audio.SampleRate)))
	if got := at("неизмеренный"); abs(float64(got)-float64(want)) > 8 {
		t.Errorf("неизмеренный трек звучит выборкой %d, ожидалась ≈%d (как есть)", got, want)
	}
	// Измерение встало — тот же магазин умножает.
	s.put("измеренный", 0.5)
	if got := at("измеренный"); abs(float64(got)-float64(want)*0.5) > 8 {
		t.Errorf("измеренный трек звучит выборкой %d, ожидалась ≈%d (×0,5)", got, int(float64(want)*0.5))
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// memFile — файл трека для Measure: готов сразу, открывается повторно.
type memFile struct {
	data []byte
}

func (f *memFile) Open() (audio.Reader, error) { return &byteReader{data: f.data}, nil }
func (f *memFile) Done() <-chan struct{}       { return finishedShared }
func (f *memFile) Err() error                  { return nil }

// TestMeasureAndPersist: измерение попадает в магазин и переживает перезагрузку.
func TestMeasureAndPersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loudness.json")
	s := New(path)
	tone, err := os.ReadFile("../audio/testdata/tone-44k.wav")
	if err != nil {
		t.Fatal(err)
	}
	s.Measure("d1", &memFile{data: tone})
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if s.known("d1") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if g := s.Gain("d1"); g == 1 {
		t.Fatal("измерение не попало в магазин")
	}
	s.save()
	again := New(path)
	if g := again.Gain("d1"); g != s.Gain("d1") {
		t.Errorf("после перезагрузки gain %v, был %v", g, s.Gain("d1"))
	}
}
