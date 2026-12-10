//go:build linux

package desktop

import (
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"gramofon/internal/domain"
	"gramofon/internal/player"
)

func TestPlayerProperties(t *testing.T) {
	track := &domain.Track{DocID: 1000, Title: "Волна", Artist: "Месяц Сентябрь", Duration: 72 * time.Second}
	art := func(domain.Track) string { return "file:///tmp/cover.png" }
	s := player.Status{Track: track, State: player.Playing, Position: 3 * time.Second, Volume: .8, Repeat: player.RepeatOne}

	props := playerProperties(s, art)
	for name, want := range map[string]any{
		// Во время воспроизведения CanPlay обязан быть истинным: GNOME показывает
		// медиа-виджет только плеерам с CanPlay.
		"PlaybackStatus": "Playing", "LoopStatus": "Track", "Position": int64(3_000_000),
		"CanPause": true, "CanPlay": true, "CanSeek": true, "Volume": .8,
	} {
		if got := props[name].Value(); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	meta, ok := props["Metadata"].Value().(map[string]dbus.Variant)
	if !ok {
		t.Fatalf("Metadata имеет тип %T", props["Metadata"].Value())
	}
	for key, want := range map[string]any{
		"mpris:trackid": dbus.ObjectPath("/org/gramofon/track/1000"), "mpris:length": int64(72_000_000),
		"xesam:title": "Волна", "xesam:artist": []string{"Месяц Сентябрь"}, "mpris:artUrl": "file:///tmp/cover.png",
	} {
		v, ok := meta[key]
		if !ok {
			t.Errorf("в Metadata нет %s", key)
			continue
		}
		if got := v.Value(); !reflect.DeepEqual(got, want) {
			t.Errorf("Metadata[%s] = %v, want %v", key, got, want)
		}
	}

	// Тикающая позиция — не изменение; пауза и новая обложка — изменение.
	next := s
	next.Position = 4 * time.Second
	if diff := changedProps(props, playerProperties(next, art)); len(diff) != 0 {
		t.Errorf("позиция не должна попадать в изменение: %v", diff)
	}
	next.State = player.Paused
	diff := changedProps(props, playerProperties(next, art))
	// CanPlay и CanPause при паузе не меняются: пока трек загружен, оба
	// действия применимы. Статус — меняется.
	for _, name := range []string{"PlaybackStatus"} {
		if _, ok := diff[name]; !ok {
			t.Errorf("после паузы изменилось бы %s", name)
		}
	}
	for _, name := range []string{"CanPlay", "CanPause", "CanSeek"} {
		if _, ok := diff[name]; ok {
			t.Errorf("после паузы не должно меняться %s", name)
		}
	}
	diff = changedProps(props, playerProperties(s, func(domain.Track) string { return "" }))
	if _, ok := diff["Metadata"]; !ok {
		t.Error("исчезновение обложки должно менять Metadata")
	}
}

func TestMediaMappings(t *testing.T) {
	for state, want := range map[player.State]string{
		player.Stopped: "Stopped", player.Loading: "Stopped", player.Playing: "Playing", player.Paused: "Paused",
	} {
		if got := playbackStatus(state); got != want {
			t.Errorf("playbackStatus(%v) = %s, want %s", state, got, want)
		}
	}
	if loopStatus(player.RepeatAll) != "Playlist" {
		t.Errorf("LoopStatus для RepeatAll = %s", loopStatus(player.RepeatAll))
	}
	for s, want := range map[string]player.Repeat{"None": player.RepeatOff, "Playlist": player.RepeatAll, "Track": player.RepeatOne} {
		if got, ok := parseLoopStatus(s); !ok || got != want {
			t.Errorf("parseLoopStatus(%s) = %v, %v", s, got, ok)
		}
	}
	if _, ok := parseLoopStatus("Forever"); ok {
		t.Error("неизвестный LoopStatus не должен разбираться")
	}
	if micros(-time.Second) != 0 {
		t.Error("отрицательная позиция должна обрезаться до нуля")
	}
	if trackID(nil) != noTrack {
		t.Error("без трека идентификатор должен быть noTrack")
	}
}

// godbus регистрирует на шине только функции, возвращающие *dbus.Error, и
// молча пропускает остальные — ошибка всплывает лишь как UnknownMethod от
// среды. Проверяем то же самое заранее, по описанию из spec().
func TestMediaSignatures(t *testing.T) {
	errType := reflect.TypeOf(&dbus.Error{})
	root := reflect.ValueOf(&mediaRoot{})
	props := reflect.ValueOf(&mediaProps{})
	table := (&mediaControl{m: &Media{}}).table()

	for _, iface := range spec().Interfaces {
		for _, method := range iface.Methods {
			in := 0
			for _, arg := range method.Args {
				if arg.Direction == "in" {
					in++
				}
			}
			var fn any
			switch iface.Name {
			case rootIface:
				if v := root.MethodByName(method.Name); v.IsValid() {
					fn = v.Interface()
				}
			case playerIface:
				fn = table[method.Name]
			case propsIface:
				if v := props.MethodByName(method.Name); v.IsValid() {
					fn = v.Interface()
				}
			}
			if fn == nil {
				t.Errorf("для %s.%s нет обработчика", iface.Name, method.Name)
				continue
			}
			typ := reflect.TypeOf(fn)
			if typ.Kind() != reflect.Func || typ.NumOut() == 0 || typ.Out(typ.NumOut()-1) != errType {
				t.Errorf("%s.%s: godbus не зарегистрирует сигнатуру %s", iface.Name, method.Name, typ)
				continue
			}
			if typ.NumIn() != in {
				t.Errorf("%s.%s: %d аргументов, в описании для среды %d", iface.Name, method.Name, typ.NumIn(), in)
			}
		}
	}
}

// fakeSource запоминает команды, не имея плеера.
type fakeSource struct {
	status player.Status
	calls  []string
	seeks  []time.Duration
}

func (f *fakeSource) Status() player.Status                { return f.status }
func (f *fakeSource) Subscribe(func(player.Status)) func() { return func() {} }
func (f *fakeSource) Toggle()                              { f.calls = append(f.calls, "toggle") }
func (f *fakeSource) Next()                                { f.calls = append(f.calls, "next") }
func (f *fakeSource) Prev()                                { f.calls = append(f.calls, "prev") }
func (f *fakeSource) Seek(d time.Duration)                 { f.seeks = append(f.seeks, d) }
func (*fakeSource) SetRepeat(player.Repeat)                {}
func (*fakeSource) SetShuffle(bool)                        {}
func (*fakeSource) SetVolume(float64)                      {}
func (*fakeSource) Art(domain.Track) string                { return "" }

// refreshArtSource отдаёт путь обложки один раз — как artFor: тот подменяет
// файл настоящей обложки и просит Refresh, только впервые её найдя; при
// повторных опросах путь уже подставлен, и Refresh не нужен.
type refreshArtSource struct {
	fakeSource
	m     *Media
	asked int32
}

func (f *refreshArtSource) Art(domain.Track) string {
	if atomic.AddInt32(&f.asked, 1) > 1 {
		return "" // настоящая уже подставлена: refreshMediaArt вышел бы сразу
	}
	f.m.Refresh() // как refreshMediaArt после записи файла
	return "file:///tmp/обложка-real.png"
}

// Первое же событие плеера с находкой обложки звало Refresh из-под замка
// changed: вложенный Lock на том же мьютексе запирал горутину событий
// навсегда — в приложении замирали и панель плеера, и медиа-виджет среды.
func TestChangedSurvivesArtRefresh(t *testing.T) {
	conn, err := dbus.SessionBus()
	if err != nil {
		t.Skipf("нет шины сеанса: %v", err)
	}
	defer conn.Close()

	src := &refreshArtSource{}
	src.status = player.Status{
		Track: &domain.Track{DocID: 9, Title: "Дедлок", Artist: "Тесты", Duration: time.Minute},
		State: player.Playing,
	}
	m := &Media{src: src, conn: conn, cancel: func() {}}
	src.m = m

	done := make(chan struct{})
	go func() {
		m.changed(src.status)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("changed заперся на вложенном Refresh: события плеера встали")
	}
}

func TestMediaCommands(t *testing.T) {
	cases := []struct {
		name  string
		state player.State
		call  func(*mediaControl) *dbus.Error
		want  []string
	}{
		{"PlayPause в загрузке — пауза", player.Loading, (*mediaControl).toggle, []string{"toggle"}},
		{"Play в загрузке не мешает", player.Loading, (*mediaControl).play, nil},
		{"Play на паузе снимает её", player.Paused, (*mediaControl).play, []string{"toggle"}},
		{"Play во время звучания лишний", player.Playing, (*mediaControl).play, nil},
		{"Pause останавливает звук", player.Playing, (*mediaControl).pause, []string{"toggle"}},
		{"Pause на паузе лишний", player.Paused, (*mediaControl).pause, nil},
		{"Next", player.Playing, (*mediaControl).next, []string{"next"}},
		{"Previous", player.Playing, (*mediaControl).previous, []string{"prev"}},
	}
	for _, tc := range cases {
		src := &fakeSource{status: player.Status{State: tc.state}}
		if err := tc.call(&mediaControl{m: &Media{src: src}}); err != nil {
			t.Errorf("%s: лишняя ошибка %v", tc.name, err)
		}
		if !reflect.DeepEqual(src.calls, tc.want) {
			t.Errorf("%s: команды %v, want %v", tc.name, src.calls, tc.want)
		}
	}

	// Перемотка: относительная — от текущей позиции, точная — только для текущего трека.
	track := &domain.Track{DocID: 7}
	src := &fakeSource{status: player.Status{Track: track, Position: 10 * time.Second}}
	c := &mediaControl{m: &Media{src: src}}
	c.seekBy(30_000_000)
	c.setPosition("/org/gramofon/track/8", 5_000_000)
	c.setPosition(trackID(track), 5_000_000)
	want := []time.Duration{40 * time.Second, 5 * time.Second}
	if !reflect.DeepEqual(src.seeks, want) {
		t.Errorf("перемотки %v, want %v", src.seeks, want)
	}
}
