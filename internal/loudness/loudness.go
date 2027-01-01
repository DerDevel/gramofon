// Package loudness — нормализация громкости: у канальных файлов она гуляёт
// от тихих до оглушающих, и каждый следующий трек — лотерея. Громкость
// трека измеряется по файлу один раз (средний квадрат выборок по всему треку),
// множитель сохраняется рядом с настройками и применяется к потоку на лету.
// Цель — RMS −14 dBFS, как у стриминговых сервисов; подъём ограничен +8 дБ,
// а перед клиппингом множитель поджимается по пику.
package loudness

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/jsonfile"
)

// Цель и границы: RMS −14 dBFS, множитель не выше +8 дБ и не ниже −12 дБ.
var (
	targetRMS = math.Pow(10, -14.0/20)
	maxGain   = math.Pow(10, 8.0/20)
	minGain   = math.Pow(10, -12.0/20)
)

const peakHead = 0.99 // запас до клиппинга по пику

// File — файл трека, из которого измеряется громкость: тот же набор
// возможностей, что у файла кэша плеера.
type File interface {
	Open() (audio.Reader, error)
	Done() <-chan struct{}
	Err() error
}

// Store — измеренные множители по трекам. Небольшой: одна строка на трек.
// Вызовы из читающих потоков (Gain на каждое чтение) и из фоновых измерений
// идут одновременно, поэтому замок читательский.
type Store struct {
	path string

	mu      sync.RWMutex
	gains   map[string]float64
	enabled bool
	dirty   bool
	flush   *time.Timer
}

// New читает сохранённые множители; их отсутствие — не ошибка: измерится по
// ходу прослушивания. Нормализация включена по умолчанию.
func New(path string) *Store {
	s := &Store{path: path, gains: map[string]float64{}, enabled: true}
	var data struct {
		Gains map[string]float64 `json:"gains"`
	}
	if err := jsonfile.Read(path, &data); err == nil {
		for id, g := range data.Gains {
			if g > 0 && g <= maxGain {
				s.gains[id] = g
			}
		}
	}
	return s
}

// Gain — множитель громкости трека: 1, если нормализация выключена или трек
// ещё не измерен. Зовётся на каждое чтение звука — без лишней работы.
func (s *Store) Gain(id string) float64 {
	if !s.enabledState() {
		return 1
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.gains[id]
	if !ok {
		return 1 // трек ещё не измерен: играет как есть — измерение подставит свой множитель, когда будет готов
	}
	return g
}

// enabledState — включена ли нормализация сейчас.
func (s *Store) enabledState() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.enabled
}

// SetEnabled включает и выключает нормализацию; действует и на играющий
// трек — Gain читается на каждом чтении потока.
func (s *Store) SetEnabled(on bool) {
	s.mu.Lock()
	s.enabled = on
	s.mu.Unlock()
}

// Measure измеряет файл трека в фоне; вызов безопасен, пока файл читает
// воспроизведение — измерение открывает своего читателя. Уже измеренный
// трек не измеряется снова.
func (s *Store) Measure(id string, f File) {
	go func() {
		select {
		case <-f.Done():
		case <-time.After(10 * time.Minute):
			return
		}
		if f.Err() != nil || s.known(id) {
			return
		}
		r, err := f.Open()
		if err != nil {
			return
		}
		gain, err := Analyze(r, 0)
		r.Close()
		if err != nil {
			return
		}
		s.put(id, gain)
	}()
}

// known — множитель уже измерен.
func (s *Store) known(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.gains[id]
	return ok
}

// put сохраняет множитель и просит сброс на диск — не чаще раза в секунду:
// измерения приходят пачками, когда готовятся соседние треки.
func (s *Store) put(id string, gain float64) {
	s.mu.Lock()
	s.gains[id] = gain
	dirty := !s.dirty
	s.dirty = true
	if dirty {
		s.flush = time.AfterFunc(time.Second, s.save)
	}
	s.mu.Unlock()
}

// save пишет множители на диск.
func (s *Store) save() {
	s.mu.Lock()
	s.dirty = false
	data := struct {
		Gains map[string]float64 `json:"gains"`
	}{Gains: s.gains}
	s.mu.Unlock()
	if err := jsonfile.Write(s.path, data, 0o600); err != nil {
		fmt.Println("не удалось сохранить громкость треков:", err)
	}
}

// Wrap оборачивает поток звука множителем громкости трека. Множитель
// читается на каждое чтение: смена «включено/выключено» действует и на
// играющий трек, и на уже приготовленный следующий.
func (s *Store) Wrap(src audio.Stream, id string) audio.Stream {
	return &gainStream{Store: s, id: id, src: src}
}

// gainStream — поток с умножением выборок int16 LE. Когда множитель равен
// единице (выключено, не измерено или уже на цели), байты идут как есть.
type gainStream struct {
	*Store
	id  string
	src audio.Stream
}

func (g *gainStream) Read(p []byte) (int, error) {
	n, err := g.src.Read(p)
	if gain := g.Gain(g.id); gain != 1 {
		scale(p[:n], gain)
	}
	return n, err
}

func (g *gainStream) Seek(pos time.Duration) error { return g.src.Seek(pos) }
func (g *gainStream) Len() time.Duration           { return g.src.Len() }
func (g *gainStream) Close() error                 { return g.src.Close() }

// scale умножает выборки int16 LE на gain с прижимом к границам формата.
func scale(p []byte, gain float64) {
	for i := 0; i+1 < len(p); i += 2 {
		v := int32(int16(binary.LittleEndian.Uint16(p[i:])))
		scaled := int32(math.Round(float64(v) * gain))
		switch {
		case scaled > 32767:
			scaled = 32767
		case scaled < -32768:
			scaled = -32768
		}
		binary.LittleEndian.PutUint16(p[i:], uint16(int16(scaled)))
	}
}

// Analyze измеряет громкость потока и возвращает множитель до целевой RMS.
// Поток прочитывается целиком — так громкость честна для всего трека, а не
// только вступления.
func Analyze(r audio.Reader, hint time.Duration) (float64, error) {
	stream, err := audio.Open(r, hint)
	if err != nil {
		return 0, err
	}
	defer stream.Close()

	buf := make([]byte, 64*1024)
	var (
		sumSq float64
		peak  float64
		count int64
	)
	for {
		n, err := stream.Read(buf)
		n -= n % 2 // выборки целые: нечётный хвост — не наш
		for i := 0; i < n; i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(buf[i:])))
			sumSq += v * v
			if a := math.Abs(v); a > peak {
				peak = a
			}
		}
		count += int64(n / 2)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return 0, err
			}
			break
		}
	}
	if count < audio.SampleRate { // меньше секунды звука мерить нельзя
		return 0, fmt.Errorf("слишком короткий трек для измерения громкости")
	}
	rms := math.Sqrt(sumSq/float64(count)) / 32768
	if rms < 1e-5 {
		return 0, fmt.Errorf("трек почти без звука — громкость не измерить")
	}
	gain := min(max(targetRMS/rms, minGain), maxGain)
	if limit := peakHead / (peak / 32768); limit < gain {
		gain = limit // подъём упёрся в пик: клиппинга не будет
	}
	return max(gain, minGain), nil
}
