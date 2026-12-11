package library

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gramofon/internal/domain"
)

func track(id string) domain.Track {
	return domain.Track{ID: id, Title: "Трек " + id, Duration: 3 * time.Minute}
}

func ids(ts []domain.Track) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.ID
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// open открывает медиатеку во временной папке и после теста дожидается её
// записи: фоновый писатель не должен застать уже удалённую папку.
func open(t *testing.T) *Library {
	t.Helper()
	l, err := Open(filepath.Join(t.TempDir(), "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Flush)
	return l
}

func TestLikedAndRecent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Flush)
	if l.ToggleLike(track("d1")); !l.IsLiked("d1") {
		t.Error("после первого переключения трек должен быть в «Любимом»")
	}
	l.ToggleLike(track("d2"))
	// «Любимое» читается от последних добавленных: d2 лайкнут позже d1.
	if got := ids(l.Liked()); !eq(got, []string{"d2", "d1"}) {
		t.Errorf("Любимое: %v", got)
	}
	l.ToggleLike(track("d2")) // сняли лайк
	l.ToggleLike(track("d2")) // вернули: снова в начале списка
	if got := ids(l.Liked()); !eq(got, []string{"d2", "d1"}) {
		t.Errorf("Любимое после возврата лайка: %v", got)
	}
	if l.ToggleLike(track("d1")); l.IsLiked("d1") {
		t.Error("после второго переключения трек должен уйти из «Любимого»")
	}
	l.AddRecent(track("d3"))
	l.AddRecent(track("d1"))
	l.AddRecent(track("d3"))
	if got := ids(l.Recent()); !eq(got, []string{"d3", "d1"}) {
		t.Errorf("Недавние: %v (без повторов, свежие сверху)", got)
	}

	// Всё переживает перезапуск.
	l.Flush() // на выходе приложение ждёт записи — то же делает тест
	l2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(l2.Recent()); !l2.IsLiked("d2") || !eq(got, []string{"d3", "d1"}) {
		t.Errorf("после перезапуска: недавние %v", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("права файла медиатеки: %v, %v", info, err)
	}
}

// Изменения не ждут диска: change возвращается, пока писатель ещё не взялся
// за файл, а Flush оставляет на диске последнее состояние — даже если
// изменения шли подряд и не все успели бы записаться по одному.
func TestSaveInBackground(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const n = 300
	for i := range n {
		l.AddRecent(track(fmt.Sprintf("d%d", i)))
	}
	if recent := l.Recent(); len(recent) != recentLimit || recent[0].ID != fmt.Sprintf("d%d", n-1) {
		t.Errorf("недавние до записи: %d треков, первый %s", len(recent), recent[0].ID)
	}
	l.Flush()
	saved, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(saved.Recent()); len(got) != recentLimit || got[0] != fmt.Sprintf("d%d", n-1) || got[recentLimit-1] != fmt.Sprintf("d%d", n-recentLimit) {
		t.Errorf("после Flush на диске %d треков, первый %s, последний %s", len(got), got[0], got[len(got)-1])
	}
	if _, ok := saved.Track("d0"); !ok {
		t.Error("метаданные всех треков должны сохраниться")
	}
	// После Flush незаписанного не остаётся: повторный вызов возвращается сразу.
	l.Flush()
}

func TestPlaylists(t *testing.T) {
	l := open(t)
	p := l.CreatePlaylist("Для дороги")
	if p.ID == "" || p.ID == domain.LikedID {
		t.Fatalf("id плейлиста %q", p.ID)
	}
	l.AddToPlaylist(p.ID, []domain.Track{track("d1"), track("d2")})
	l.AddToPlaylist(p.ID, []domain.Track{track("d1")}) // повтор не добавляется
	got, ok := l.Playlist(p.ID)
	if !ok || got.Name != "Для дороги" || !eq(got.TrackIDs, []string{"d1", "d2"}) {
		t.Fatalf("плейлист %+v", got)
	}
	l.AddToPlaylist(domain.LikedID, []domain.Track{track("d9")})
	if got, ok := l.Playlist(domain.LikedID); !ok || got.Name != "Любимое" || !eq(got.TrackIDs, []string{"d9"}) {
		t.Errorf("«Любимое» как плейлист: %+v", got)
	}
	l.RenamePlaylist(p.ID, "Спорт")
	l.RemoveFromPlaylist(p.ID, "d1")
	if got, _ := l.Playlist(p.ID); got.Name != "Спорт" || !eq(got.TrackIDs, []string{"d2"}) {
		t.Errorf("после переименования и удаления: %+v", got)
	}
	if _, ok := l.Track("d1"); !ok {
		t.Error("метаданные трека должны остаться в медиатеке")
	}
	l.DeletePlaylist(p.ID)
	if _, ok := l.Playlist(p.ID); ok {
		t.Error("плейлист должен быть удалён")
	}
}

func TestSourcesAndDataIndependence(t *testing.T) {
	l := open(t)
	a := domain.Source{ID: 1, Kind: domain.SourceChannel, Title: "Музыка"}
	l.AddSource(a)
	l.AddSource(domain.Source{ID: 2, Kind: domain.SourceChannel, Title: "Джаз"})
	l.AddSource(domain.Source{ID: 1, Kind: domain.SourceChannel, Title: "Музыка (новая)"}) // тот же канал — обновляется

	data := l.Data()
	data.Tracks["d1"] = track("d1") // копия не должна влиять на библиотеку
	if _, ok := l.Track("d1"); ok {
		t.Error("Data() должен возвращать независимую копию")
	}
	if src := l.Sources(); len(src) != 2 || src[0].Title != "Музыка (новая)" {
		t.Errorf("источники: %+v", src)
	}
	l.RemoveSource(a)
	if src := l.Sources(); len(src) != 1 || src[0].ID != 2 {
		t.Errorf("после удаления: %+v", src)
	}
}

func TestSubscribeAndCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	l, _ := Open(path)
	n := 0
	cancel := l.Subscribe(func() { n++ })
	l.AddRecent(track("d1"))
	l.AddRecent(track("d2"))
	cancel()
	l.AddRecent(track("d3"))
	if n != 2 {
		t.Errorf("%d уведомлений, ожидалось 2", n)
	}
	l.Flush() // иначе писатель вернул бы файл уже после порчи
	if err := os.WriteFile(path, []byte("{не json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Error("повреждённый файл должен давать ошибку")
	}
}
