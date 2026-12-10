//go:build linux

package desktop

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"gramofon/internal/brand"
	"gramofon/internal/domain"
	"gramofon/internal/player"
)

// MPRIS — протокол, по которому рабочее окружение (GNOME, KDE) узнаёт о
// плеерах: системный медиа-виджет и медиа-клавиши работают через него.
const (
	mediaName   = "org.mpris.MediaPlayer2.gramofon"
	mediaPath   = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
	propsIface  = "org.freedesktop.DBus.Properties"
	specIface   = "org.freedesktop.DBus.Introspectable"
	noTrack     = dbus.ObjectPath("/org/gramofon/track/none")
)

// Media — плеер, зарегистрированный на шине сеанса.
type Media struct {
	src    MediaSource
	conn   *dbus.Conn
	cancel func()
	quit   func()

	mu   sync.Mutex
	prev map[string]dbus.Variant // что уже отправлено: шлём только изменения
	last player.Status           // предыдущий статус: его позиция и время события
	at   time.Time
}

// ServeMedia регистрирует плеер под именем приложения. quit вызывается,
// когда среда просит закрыть плеер. Ошибка — если шины сеанса нет или имя
// уже занято другим экземпляром.
func ServeMedia(src MediaSource, quit func()) (*Media, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}
	released, err := conn.RequestName(mediaName, dbus.NameFlagDoNotQueue)
	if err == nil && released != dbus.RequestNameReplyPrimaryOwner {
		err = errors.New("имя на шине уже занято — второй экземпляр?")
	}
	if err != nil {
		conn.Close()
		return nil, err
	}

	m := &Media{src: src, conn: conn, quit: quit}
	conn.Export(&mediaRoot{m: m}, mediaPath, rootIface)
	if err := conn.ExportMethodTable((&mediaControl{m: m}).table(), mediaPath, playerIface); err != nil {
		conn.Close()
		return nil, err
	}
	conn.Export(&mediaProps{m: m}, mediaPath, propsIface)
	conn.Export(introspect.NewIntrospectable(spec()), mediaPath, specIface)
	// Первое PropertiesChanged (сам статус) подписка принесёт сама.
	m.emit(rootIface, rootProperties())
	m.cancel = src.Subscribe(m.changed)
	return m, nil
}

// Close снимает регистрацию.
func (m *Media) Close() {
	m.cancel()
	m.conn.Close()
}

// Refresh просит виджет перечитать свойства — например, появилась обложка.
// Вызов асинхронный: Refresh зовут из самого пути changed — поиск обложки в
// Art подменяет файл и просит обновления, и вложенный changed на той же
// горутине запирся бы на собственном мьютексе.
func (m *Media) Refresh() { go m.changed(m.src.Status()) }

// changed принимает события плеера. Позиция меняется каждые 200 мс — её
// виджет спрашивает сам, поэтому PropertiesChanged уходит только когда
// изменилось что-то ещё; скачок позиции — сигналом Seeked.
func (m *Media) changed(s player.Status) {
	m.mu.Lock()
	last, at := m.last, m.at
	m.last, m.at = s, time.Now()
	m.mu.Unlock()

	// Свойства вычисляются вне замка: среди них обложка, а её поиск может
	// попросить Refresh (см. Refresh) — вложенный Lock здесь запирал поток
	// событий плеера навсегда, и в приложении замирали и панель, и виджет
	// среды. Замок нужен только для книги last/at/prev.
	props := playerProperties(s, m.src.Art)

	m.mu.Lock()
	diff := changedProps(m.prev, props)
	m.prev = props
	m.mu.Unlock()

	if len(diff) > 0 {
		m.emit(playerIface, diff)
		return
	}
	if s.Track == nil {
		return
	}
	// Пока идёт звук, позиция растёт равномерно; всё прочее — перемотка.
	shift := s.Position - last.Position
	if s.State == player.Playing {
		shift -= time.Since(at)
	}
	if shift > time.Second || shift < -time.Second {
		m.conn.Emit(mediaPath, playerIface+".Seeked", micros(s.Position))
	}
}

// changedProps возвращает свойства, отличающиеся от отправленных. Позицию
// не считает: она меняется каждые 200 мс, и виджет спрашивает её сам.
func changedProps(prev, next map[string]dbus.Variant) map[string]dbus.Variant {
	diff := map[string]dbus.Variant{}
	for name, v := range next {
		if name == "Position" {
			continue
		}
		if old, ok := prev[name]; !ok || !reflect.DeepEqual(old.Value(), v.Value()) {
			diff[name] = v
		}
	}
	return diff
}

func (m *Media) emit(iface string, props map[string]dbus.Variant) {
	m.conn.Emit(mediaPath, propsIface+".PropertiesChanged", iface, props, []string{})
}

// playerProperties — снимок интерфейса Player по статусу плеера.
// Can* — «действие применимо к загруженному треку», а не «плеер стоит»:
// по спецификации Play и Pause осмыслены и во время воспроизведения.
// GNOME показывает медиа-виджет только плеерам с CanPlay.
func playerProperties(s player.Status, art func(domain.Track) string) map[string]dbus.Variant {
	hasTrack := s.Track != nil
	return map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant(playbackStatus(s.State)),
		"LoopStatus":     dbus.MakeVariant(loopStatus(s.Repeat)),
		"Shuffle":        dbus.MakeVariant(s.Shuffle),
		"Volume":         dbus.MakeVariant(s.Volume),
		"Rate":           dbus.MakeVariant(1.0),
		"MinimumRate":    dbus.MakeVariant(1.0),
		"MaximumRate":    dbus.MakeVariant(1.0),
		"Position":       dbus.MakeVariant(micros(s.Position)),
		"Metadata":       dbus.MakeVariant(metadata(s.Track, art)),
		"CanGoNext":      dbus.MakeVariant(hasTrack),
		"CanGoPrevious":  dbus.MakeVariant(hasTrack),
		"CanPlay":        dbus.MakeVariant(hasTrack),
		"CanPause":       dbus.MakeVariant(hasTrack),
		"CanSeek":        dbus.MakeVariant(hasTrack && s.State != player.Loading),
		"CanControl":     dbus.MakeVariant(true),
	}
}

// rootProperties — интерфейс org.mpris.MediaPlayer2.
func rootProperties() map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"CanQuit":             dbus.MakeVariant(true),
		"CanRaise":            dbus.MakeVariant(false),
		"HasTrackList":        dbus.MakeVariant(false),
		"Identity":            dbus.MakeVariant(brand.AppName),
		"DesktopEntry":        dbus.MakeVariant(brand.AppID),
		"SupportedUriSchemes": dbus.MakeVariant([]string{}),
		"SupportedMimeTypes":  dbus.MakeVariant([]string{}),
	}
}

func playbackStatus(s player.State) string {
	// Загрузка файла для среды — тоже «остановлен»: звук ещё не идёт.
	return [...]string{"Stopped", "Stopped", "Playing", "Paused"}[s]
}

func loopStatus(r player.Repeat) string {
	return [...]string{"None", "Playlist", "Track"}[r]
}

func parseLoopStatus(s string) (player.Repeat, bool) {
	r, ok := map[string]player.Repeat{"None": player.RepeatOff, "Playlist": player.RepeatAll, "Track": player.RepeatOne}[s]
	return r, ok
}

func micros(d time.Duration) int64 { return int64(max(d, 0) / time.Microsecond) }

// trackID идентифицирует трек для SetPosition.
func trackID(t *domain.Track) dbus.ObjectPath {
	if t == nil {
		return noTrack
	}
	return dbus.ObjectPath(fmt.Sprintf("/org/gramofon/track/%d", t.DocID))
}

func metadata(t *domain.Track, art func(domain.Track) string) map[string]dbus.Variant {
	if t == nil {
		return map[string]dbus.Variant{"mpris:trackid": dbus.MakeVariant(noTrack)}
	}
	meta := map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant(trackID(t)),
		"mpris:length":  dbus.MakeVariant(micros(t.Duration)),
		"xesam:title":   dbus.MakeVariant(t.DisplayTitle()),
		"xesam:artist":  dbus.MakeVariant([]string{t.DisplayArtist()}),
	}
	if t.Album != "" {
		meta["xesam:album"] = dbus.MakeVariant(t.Album)
	}
	if u := art(*t); u != "" {
		meta["mpris:artUrl"] = dbus.MakeVariant(u)
	}
	return meta
}

// ---- Обработчики шины ------------------------------------------------------

// Все обработчики возвращают *dbus.Error, даже когда ошибаться не могут:
// godbus регистрирует на шине только такие функции, остальные молча
// пропускает — и шина отвечает UnknownMethod.

// mediaRoot — org.mpris.MediaPlayer2: окно поднимать не умеем, закрыть можем.
type mediaRoot struct{ m *Media }

func (*mediaRoot) Raise() *dbus.Error { return nil }

func (r *mediaRoot) Quit() *dbus.Error {
	r.m.quit()
	return nil
}

// mediaControl — команды воспроизведения.
type mediaControl struct{ m *Media }

// table связывает имена методов MPRIS с обработчиками. Таблица вместо
// Export по методам: метод с именем Seek сбивает vet (он ждёт сигнатуру
// io.Seeker).
func (c *mediaControl) table() map[string]any {
	return map[string]any{
		"Next": c.next, "Previous": c.previous, "PlayPause": c.toggle, "Play": c.play,
		"Pause": c.pause, "Stop": c.pause, "Seek": c.seekBy, "SetPosition": c.setPosition,
	}
}

func (c *mediaControl) next() *dbus.Error     { c.m.src.Next(); return nil }
func (c *mediaControl) previous() *dbus.Error { c.m.src.Prev(); return nil }
func (c *mediaControl) toggle() *dbus.Error   { c.m.src.Toggle(); return nil }

// play не трогает загрузку: Toggle в это время ставит паузу, а не снимает.
func (c *mediaControl) play() *dbus.Error {
	switch c.m.src.Status().State {
	case player.Paused, player.Stopped:
		c.m.src.Toggle()
	}
	return nil
}

// Stop у плеера означает паузу: очередь остаётся на месте.
func (c *mediaControl) pause() *dbus.Error {
	if c.m.src.Status().State == player.Playing {
		c.m.src.Toggle()
	}
	return nil
}

func (c *mediaControl) seekBy(offset int64) *dbus.Error {
	pos := c.m.src.Status().Position
	c.m.src.Seek(pos + time.Duration(offset)*time.Microsecond)
	return nil
}

func (c *mediaControl) setPosition(id dbus.ObjectPath, position int64) *dbus.Error {
	if trackID(c.m.src.Status().Track) == id {
		c.m.src.Seek(time.Duration(position) * time.Microsecond)
	}
	return nil
}

// mediaProps — org.freedesktop.DBus.Properties для обоих интерфейсов.
type mediaProps struct{ m *Media }

func (p *mediaProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	props, err := p.all(iface)
	if err != nil {
		return dbus.Variant{}, err
	}
	v, ok := props[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"нет свойства " + name})
	}
	return v, nil
}

func (p *mediaProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	return p.all(iface)
}

// Set — среда меняет повтор, перемешивание или громкость.
func (p *mediaProps) Set(iface, name string, v dbus.Variant) *dbus.Error {
	invalid := func(what string) *dbus.Error {
		return dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{what})
	}
	if iface != playerIface {
		return invalid("свойство только для чтения: " + name)
	}
	switch name {
	case "LoopStatus":
		status, ok := v.Value().(string)
		r, known := parseLoopStatus(status)
		if !ok || !known {
			return invalid("неизвестный LoopStatus")
		}
		p.m.src.SetRepeat(r)
	case "Shuffle":
		on, ok := v.Value().(bool)
		if !ok {
			return invalid("Shuffle должен быть логическим")
		}
		p.m.src.SetShuffle(on)
	case "Volume":
		vol, ok := v.Value().(float64)
		if !ok {
			return invalid("Volume должен быть числом")
		}
		p.m.src.SetVolume(vol)
	default:
		return invalid("свойство только для чтения: " + name)
	}
	p.m.changed(p.m.src.Status())
	return nil
}

func (p *mediaProps) all(iface string) (map[string]dbus.Variant, *dbus.Error) {
	switch iface {
	case rootIface:
		return rootProperties(), nil
	case playerIface:
		return playerProperties(p.m.src.Status(), p.m.src.Art), nil
	}
	return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
}

// spec — описание объекта для Introspect: среды узнают по нему, какие
// команды поддержаны.
func spec() *introspect.Node {
	const x, o, d, s, b, asv = "x", "o", "d", "s", "b", "a{sv}"
	in := func(name, typ string) introspect.Arg { return introspect.Arg{Name: name, Direction: "in", Type: typ} }
	out := func(name, typ string) introspect.Arg { return introspect.Arg{Name: name, Direction: "out", Type: typ} }
	read := func(name, typ string) introspect.Property {
		return introspect.Property{Name: name, Access: "read", Type: typ}
	}
	rw := func(name, typ string) introspect.Property {
		return introspect.Property{Name: name, Access: "readwrite", Type: typ}
	}
	method := func(name string, args ...introspect.Arg) introspect.Method {
		return introspect.Method{Name: name, Args: args}
	}
	return &introspect.Node{
		Name: "MediaPlayer2",
		Interfaces: []introspect.Interface{
			{Name: specIface},
			{Name: propsIface, Methods: []introspect.Method{
				method("Get", in("interface_name", s), in("property_name", s), out("value", "v")),
				method("Set", in("interface_name", s), in("property_name", s), in("value", "v")),
				method("GetAll", in("interface_name", s), out("props", asv)),
			}, Signals: []introspect.Signal{{Name: "PropertiesChanged", Args: []introspect.Arg{
				out("interface_name", s), out("changed_properties", asv), out("invalidated_properties", "as"),
			}}}},
			{Name: rootIface, Methods: []introspect.Method{method("Raise"), method("Quit")}, Properties: []introspect.Property{
				read("CanQuit", b), read("CanRaise", b), read("HasTrackList", b), read("Identity", s),
				read("DesktopEntry", s), read("SupportedUriSchemes", "as"), read("SupportedMimeTypes", "as"),
			}},
			{
				Name: playerIface,
				Methods: []introspect.Method{
					method("Next"), method("Previous"), method("Pause"), method("PlayPause"), method("Stop"), method("Play"),
					method("Seek", in("offset", x)), method("SetPosition", in("track_id", o), in("position", x)),
				},
				Signals: []introspect.Signal{{Name: "Seeked", Args: []introspect.Arg{out("position", x)}}},
				Properties: []introspect.Property{
					read("PlaybackStatus", s), rw("LoopStatus", s), read("Rate", d), rw("Shuffle", b),
					read("Metadata", asv), rw("Volume", d), read("Position", x), read("MinimumRate", d),
					read("MaximumRate", d), read("CanGoNext", b), read("CanGoPrevious", b), read("CanPlay", b),
					read("CanPause", b), read("CanSeek", b), read("CanControl", b),
				},
			},
		},
	}
}
