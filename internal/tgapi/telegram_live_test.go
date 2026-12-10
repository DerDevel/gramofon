package tgapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// liveKey читает ключ приложения из GRAMOFON_API_ID и GRAMOFON_API_HASH —
// секрет в репозиторий не попадает. Без ключа живая проверка пропускается.
func liveKey(t *testing.T) (int, string) {
	t.Helper()
	id, err := strconv.Atoi(os.Getenv("GRAMOFON_API_ID"))
	hash := os.Getenv("GRAMOFON_API_HASH")
	if testing.Short() || err != nil || id <= 0 || hash == "" {
		t.Skip("нужны GRAMOFON_API_ID и GRAMOFON_API_HASH")
	}
	return id, hash
}

// TestLiveConnect — настоящий Telegram принимает ключ приложения: соединение
// устанавливается, сессия сохраняется, вход ещё не выполнен:
//
//	GRAMOFON_API_ID=… GRAMOFON_API_HASH=… go test -v -run TestLiveConnect ./internal/tgapi/
func TestLiveConnect(t *testing.T) {
	id, hash := liveKey(t)
	session := filepath.Join(t.TempDir(), "session.json")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	gw, err := Connect(ctx, id, hash, session)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer gw.Close()
	if _, err := gw.Self(ctx); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("Self до входа = %v, want ErrNotAuthorized", err)
	}
	if !SessionExists(session) {
		t.Error("сессия не сохранилась")
	}
}

// liveSession — путь к файлу сессии из GRAMOFON_LIVE_SESSION, если это
// абсолютный путь к session.json; иначе живая проверка пропускается.
func liveSession(t *testing.T) string {
	t.Helper()
	path := filepath.Clean(os.Getenv("GRAMOFON_LIVE_SESSION"))
	if !filepath.IsAbs(path) || filepath.Base(path) != "session.json" {
		t.Skip("нужен GRAMOFON_LIVE_SESSION — абсолютный путь к session.json вошедшего аккаунта")
	}
	return path
}

// TestLiveAuthorized — с копией сохранённой сессии шлюз работает от имени
// аккаунта: имя, диалоги, каталог каналов и выкачка музыки страницами. Сессия
// копируется во временную папку: файл в настройках библиотека не перезаписывает.
//
//	GRAMOFON_API_ID=… GRAMOFON_API_HASH=… GRAMOFON_LIVE_SESSION=/путь/к/session.json \
//		go test -v -run TestLiveAuthorized ./internal/tgapi/
func TestLiveAuthorized(t *testing.T) {
	id, hash := liveKey(t)
	path := liveSession(t)
	data, err := os.ReadFile(path) //nolint:gosec // путь проверен в liveSession
	if err != nil {
		t.Fatalf("сессия не прочитана: %v", err)
	}
	session := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(session, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	gw, err := Connect(ctx, id, hash, session)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer gw.Close()
	if _, err := gw.Self(ctx); err != nil {
		t.Fatalf("Self: %v", err)
	}
	dialogs, err := gw.Dialogs(ctx)
	if err != nil {
		t.Fatalf("Dialogs: %v", err)
	}
	t.Logf("диалогов: %d", len(dialogs))
	catalog, err := gw.Catalog(ctx, dialogs)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if len(catalog) == 0 {
		t.Fatal("каталог публичных каналов пуст")
	}

	// Страницы идут от новых постов к старым, без повторов: вторая начинается
	// старше последнего сообщения первой.
	src := catalog[0]
	tracks, next, err := gw.MusicPage(ctx, src, 0, 100)
	if err != nil {
		t.Fatalf("MusicPage: %v", err)
	}
	if len(tracks) == 0 {
		t.Fatal("в первом канале каталога нет музыки")
	}
	seen := make(map[int]bool, len(tracks))
	for i, tr := range tracks {
		if i > 0 && tr.MessageID > tracks[i-1].MessageID {
			t.Errorf("страница идёт не от новых к старым: %d после %d", tr.MessageID, tracks[i-1].MessageID)
		}
		seen[tr.MessageID] = true
	}
	t.Logf("первая страница: %d треков, продолжение с %d", len(tracks), next)
	if next == 0 {
		return
	}
	older, _, err := gw.MusicPage(ctx, src, next, 100)
	if err != nil {
		t.Fatalf("MusicPage(продолжение): %v", err)
	}
	for _, tr := range older {
		if tr.MessageID >= next {
			t.Errorf("в продолжении сообщение %d новее точки продолжения %d", tr.MessageID, next)
		}
		if seen[tr.MessageID] {
			t.Errorf("сообщение %d повторилось на второй странице", tr.MessageID)
		}
	}
	t.Logf("вторая страница: %d треков", len(older))
}
