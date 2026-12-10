//go:build linux

package desktop

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gramofon/internal/brand"
)

// Install размещает в пользовательских каталогах (~/.local/share) launcher и
// значки: без .desktop-файла док и переключатель приложений показывают
// стандартный значок. Файлы перезаписываются, только если содержимое
// изменилось — например, программа переехала или значок обновился.
// GRAMOFON_NO_INSTALL отключает установку.
func Install() error {
	if os.Getenv("GRAMOFON_NO_INSTALL") != "" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved // symlink'ы и обёртки не должны попасть в launcher
	}
	if inTempDir(exe) || inUserCache(exe) {
		return nil // например, `go run`: файла не станет после перезагрузки или чистки кэша
	}
	return install(dataHome(), exe)
}

// inTempDir сообщает, что путь лежит в системном временном каталоге: launcher
// на такой файл стал бы мёртвой ссылкой.
func inTempDir(path string) bool {
	tmp := os.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	return strings.HasPrefix(path+string(filepath.Separator), tmp+string(filepath.Separator))
}

// inUserCache сообщает, что программа лежит в пользовательском кэше
// (~/.cache): и кэш сборки Go, куда её кладёт `go run`, и любые другие
// каталоги вроде релизных сборок — система и чистки выметают их не спрашивая,
// и launcher, однажды поставленный на такой файл, пережил исправление.
func inUserCache(path string) bool {
	base, err := os.UserCacheDir()
	if err != nil {
		return false
	}
	return strings.HasPrefix(path+string(filepath.Separator), base+string(filepath.Separator))
}

// install — сама установка; каталог и путь к программе задаются явно,
// чтобы проверять её во временном каталоге.
func install(dataHome, exe string) error {
	hicolor := filepath.Join(dataHome, "icons", "hicolor")
	files := map[string][]byte{
		filepath.Join(dataHome, "applications", brand.AppID+".desktop"): desktopEntry(exe),
		filepath.Join(hicolor, "scalable", "apps", brand.AppID+".svg"):  brand.IconSVG(),
	}
	for _, size := range brand.IconSizes {
		png, err := brand.IconPNG(size)
		if err != nil {
			return err
		}
		files[filepath.Join(hicolor, fmt.Sprintf("%dx%d", size, size), "apps", brand.AppID+".png")] = png
	}
	for path, data := range files {
		if err := writeFileIfChanged(path, data); err != nil {
			return err
		}
	}
	return nil
}

// dataHome — каталог данных пользователя по XDG (~/.local/share).
func dataHome() string {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".local", "share")
}

// desktopEntry — launcher. StartupWMClass совпадает с классом окна, который
// GOUI задаёт по идентификатору приложения, — так среда находит значок.
func desktopEntry(exe string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "[Desktop Entry]\nType=Application\nName=%s\nGenericName=Музыкальный плеер\n", brand.AppName)
	fmt.Fprintf(&b, "Exec=%s\nIcon=%s\nTerminal=false\n", quoteExec(exe), brand.AppID)
	fmt.Fprintf(&b, "Categories=AudioVideo;Audio;Music;Player;\nStartupWMClass=%s\n", brand.AppID)
	return []byte(b.String())
}

// quoteExec экранирует путь по спецификации Exec: внутри двойных кавычек
// обратный слэш, знак доллара, обратная кавычка и сама кавычка удваиваются
// обратным слэшем.
func quoteExec(path string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")
	return `"` + r.Replace(path) + `"`
}

// writeFileIfChanged создаёт каталоги и перезаписывает файл, только если
// содержимое другое; запись атомарная — через временный файл и rename.
func writeFileIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, writeErr := tmp.Write(data)
	if err := tmp.Close(); writeErr == nil {
		writeErr = err
	}
	if writeErr == nil {
		writeErr = os.Chmod(tmp.Name(), 0o644)
	}
	if writeErr == nil {
		writeErr = os.Rename(tmp.Name(), path)
	}
	if writeErr != nil {
		os.Remove(tmp.Name())
	}
	return writeErr
}
