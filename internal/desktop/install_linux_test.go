//go:build linux

package desktop

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gramofon/internal/brand"
)

func TestQuoteExec(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/gramofon":       `"/usr/bin/gramofon"`,
		`/home/a b/гра"мо\фон $1`: `"/home/a b/гра\"мо\\фон \$1"`,
	} {
		if got := quoteExec(in); got != want {
			t.Errorf("quoteExec(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestInstall(t *testing.T) {
	data := t.TempDir()
	exe := "/opt/Граммо фон/gramofon"
	if err := install(data, exe); err != nil {
		t.Fatal(err)
	}
	entry, err := os.ReadFile(filepath.Join(data, "applications", brand.AppID+".desktop"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(entry)
	for _, want := range []string{"Name=" + brand.AppName + "\n", "Exec=\"" + exe + "\"\n", "StartupWMClass=" + brand.AppID + "\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("в launcher нет %q:\n%s", want, text)
		}
	}
	for _, size := range brand.IconSizes {
		name := filepath.Join(data, "icons", "hicolor", strconv.Itoa(size)+"x"+strconv.Itoa(size), "apps", brand.AppID+".png")
		if info, err := os.Stat(name); err != nil || info.Size() == 0 {
			t.Errorf("значок %s: %v", name, err)
		}
	}

	// Повторная установка ничего не переписывает: время изменения то же.
	icon := filepath.Join(data, "icons", "hicolor", "scalable", "apps", brand.AppID+".svg")
	before := mtime(t, icon)
	time.Sleep(10 * time.Millisecond)
	if err := install(data, exe); err != nil {
		t.Fatal(err)
	}
	if after := mtime(t, icon); !after.Equal(before) {
		t.Errorf("неизменный файл переписан: %v → %v", before, after)
	}
}

func TestInTempDir(t *testing.T) {
	// `go run` собирает программу в /tmp/go-build…/exe/имя — после перезагрузки
	// файла не станет, и launcher на него оказался бы мёртвой ссылкой.
	if !inTempDir(filepath.Join(t.TempDir(), "go-build1", "b001", "exe", "gramofon")) {
		t.Error("файл во временном каталоге не распознан")
	}
	if inTempDir(filepath.Join(os.TempDir()+"-other", "gramofon")) {
		t.Error("каталог с похожим именем принят за временный")
	}
	if inTempDir("/opt/gramofon") {
		t.Error("постоянный путь принят за временный")
	}
}

func TestInGoBuildCache(t *testing.T) {
	// Новый `go run` собирает в кэш сборки (~/.cache/go-build/…): оттуда
	// launcher тоже не должен указывать на программу.
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip("нет пользовательского каталога кэша")
	}
	if !inGoBuildCache(filepath.Join(cache, "go-build", "2f", "xxx-d", "gramofon")) {
		t.Error("файл в кэше сборки Go не распознан")
	}
	if inGoBuildCache(filepath.Join(cache, "Gramofon", "gramofon")) {
		t.Error("чужой каталог в кэше принят за кэш сборки")
	}
	if inGoBuildCache("/opt/gramofon") {
		t.Error("постоянный путь принят за кэш сборки")
	}
}

func mtime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}
