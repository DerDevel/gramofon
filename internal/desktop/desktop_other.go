//go:build !linux

package desktop

// На остальных системах launcher и значки принадлежат установщику приложения,
// а тему GOUI узнаёт сам (app.Settings().ColorScheme()). Системные медиа-
// виджеты Windows и macOS требуют нативных API — пока не подключены.

func Install() error { return nil }

func WatchTheme(onChange func(Scheme)) (stop func()) {
	onChange(NoPreference)
	return func() {}
}

// Media — заглушка: закрывать и обновлять нечего.
type Media struct{}

func ServeMedia(MediaSource, func()) (*Media, error) { return &Media{}, nil }

func (*Media) Close()   {}
func (*Media) Refresh() {}
