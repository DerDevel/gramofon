// Граммофон — музыкальный плеер для Telegram на GOUI.
//
// Сервер не нужен: поиск, загрузка и воспроизведение идут напрямую с аккаунта
// пользователя по MTProto (gotd/td). Без api_id/api_hash приложение работает
// в демо-режиме — с вымышленными треками и синтезированным звуком.
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"gramofon/internal/appui"
	"gramofon/internal/brand"
	"gramofon/internal/desktop"
	"gramofon/internal/settings"
	"gramofon/internal/tgapi"
)

func main() {
	// Управление запущенным плеером из комбинаций клавиш ОС:
	// gramofon play-pause|play|pause|next|prev|stop — команды MPRIS.
	if len(os.Args) > 1 && control(os.Args[1]) {
		return
	}
	if !devMode {
		if err := desktop.Install(); err != nil {
			log.Printf("launcher не установлен: %v", err)
		}
	}
	opts := appui.Options{Dir: dataDir(), Version: brand.Version, Connect: connect}
	if err := appui.Run(opts); err != nil {
		log.Fatal(err)
	}
}

// dataDir — каталог данных: настройки, медиатека, сессия и кэш.
// GRAMOFON_HOME переопределяет его (удобно для проверок).
func dataDir() string {
	if dir := os.Getenv("GRAMOFON_HOME"); dir != "" {
		return dir
	}
	base, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	return filepath.Join(base, "Gramofon")
}

// connect выбирает шлюз: с api_id и api_hash — настоящий Telegram,
// без них — демо. Переменные окружения GRAMOFON_API_ID и GRAMOFON_API_HASH
// имеют приоритет над настройками, чтобы секрет не лежал в файле.
func connect(ctx context.Context, s settings.Settings) (tgapi.Gateway, error) {
	id, hash := s.APIID, s.APIHash
	if v, err := strconv.Atoi(os.Getenv("GRAMOFON_API_ID")); err == nil && v > 0 {
		id = v
	}
	if v := os.Getenv("GRAMOFON_API_HASH"); v != "" {
		hash = v
	}
	if id == 0 || hash == "" {
		return nil, nil
	}
	return tgapi.Connect(ctx, id, hash, filepath.Join(dataDir(), "session.json"))
}
