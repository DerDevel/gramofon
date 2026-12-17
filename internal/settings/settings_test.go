package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadUpdatePersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Settings с картой (Hotkeys) не сравниваются оператором ==.
	if !reflect.DeepEqual(s.Get(), Default()) {
		t.Errorf("новое хранилище: %+v", s.Get())
	}

	n := 0
	cancel := s.Subscribe(func(Settings) { n++ })
	got := s.Update(func(x *Settings) {
		x.Theme, x.Accent, x.APIHash = ThemeDark, "#34C77B", "секрет"
	})
	if n != 1 || got.Theme != ThemeDark {
		t.Errorf("уведомлений %d, тема %v", n, got.Theme)
	}
	cancel()
	s.Update(func(x *Settings) { x.Volume = 0.5 })
	if n != 1 {
		t.Errorf("после отписки пришло %d уведомлений", n)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := again.Get(); cfg.Accent != "#34C77B" || cfg.APIHash != "секрет" || cfg.Volume != 0.5 {
		t.Errorf("после перезапуска: %+v", cfg)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("права файла настроек: %v, %v", info, err)
	}
}

func TestCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("повреждённый файл должен давать ошибку")
	}
}
