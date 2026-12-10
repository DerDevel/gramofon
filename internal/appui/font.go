package appui

import (
	"os"
	"runtime"
	"strings"
)

// preferredFont — гарнитура интерфейса: по DESIGN.md всю систему несёт
// Roboto — от лёгких заглавных бровок до плотных заголовков. Своего шрифта
// у приложения нет: GOUI позволяет только назвать семейство, и pango
// подставляет системный гротеск, если Roboto не установлен.
const preferredFont = "Roboto"

// fontFamily — гарнитура интерфейса. GRAMOFON_FONT задаёт её явно — так
// удобно сравнивать варианты на снимках.
func fontFamily(system string) string {
	if f := strings.TrimSpace(os.Getenv("GRAMOFON_FONT")); f != "" {
		return f
	}
	if runtime.GOOS != "linux" {
		return system // системный шрифт Windows и macOS и так хорош
	}
	return preferredFont
}
