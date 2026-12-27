package appui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"gramofon/internal/settings"
)

func TestParseAccent(t *testing.T) {
	for in, ok := range map[string]bool{"#FFC91A": true, "ffc91a": true, " FFC91A ": true, "#FFC91": false, "#GGC91A": false, "": false, "жёлтый": false} {
		if _, got := ParseAccent(in); got != ok {
			t.Errorf("ParseAccent(%q): ok=%v, want %v", in, got, ok)
		}
	}
	if c, _ := ParseAccent("#34C77B"); c != (color.NRGBA{R: 0x34, G: 0xC7, B: 0x7B, A: 255}) {
		t.Errorf("цвет %v", c)
	}
}

// Пилюли — чернильные, их текст — цвет фона окна; акцент текста не несёт
// вовсе (только плитку-подпись и маркеры). Читаемость пилюли и красного
// «прямо сейчас» не должна зависеть от выбранного акцента.
func TestOnAccentContrast(t *testing.T) {
	for _, accent := range append([]string{"#000000", "#FFFFFF", "#808080", "#101010", "#FDF6E3"}, settings.Presets...) {
		for _, dark := range []bool{false, true} {
			tm := BuildTheme(dark, accent)
			if tm.OnAccent != tm.BG {
				t.Errorf("акцент %s (dark=%v): текст пилюли не фон окна", accent, dark)
			}
			if c := Contrast(tm.OnAccent, tm.Text); c < 4.5 {
				t.Errorf("акцент %s (dark=%v): контраст текста пилюли %.2f < 4.5", accent, dark, c)
			}
			// Красный «прямо сейчас» читается на фоне хоть как значок (AA крупных
			// элементов): на любом акценте он один и тот же.
			if c := Contrast(tm.Live, tm.BG); c < 3 {
				t.Errorf("dark=%v: красный «прямо сейчас» на фоне %.2f < 3", dark, c)
			}
		}
		want, _ := ParseAccent(accent)
		if got := BuildTheme(false, accent).Accent; got != want {
			t.Errorf("акцент %s не применился: %v", accent, got)
		}
	}
	if BuildTheme(true, "мусор").Accent != defaultDarkAccent {
		t.Error("невалидный акцент должен заменяться акцентом по умолчанию")
	}
	if tm := BuildTheme(true, "#FFC91A"); !tm.Dark || tm.Panel != darkPalette.Panel {
		t.Errorf("тёмная палитра %+v", tm)
	}
}

func TestStyleRules(t *testing.T) {
	rules := styleRules(BuildTheme(false, "#FFC91A"), "Inter", append([]string{"#34C77B"}, settings.Presets...), false)
	names := map[string]bool{}
	for _, r := range rules {
		names[r.Sel.Name] = true
	}
	for _, want := range []string{"window", stGreeting, stButton, stSwatchPrefix + "#34C77B"} {
		if !names[want] {
			t.Errorf("нет стиля %q", want)
		}
	}
	// «Жидкое стекло» переопределяет крупные поверхности: их стили есть и в
	// базовом наборе, и в стеклянном дополнении.
	glass := styleRules(BuildTheme(true, "#FA9000"), "Inter", settings.Presets, true)
	gnames := map[string]int{}
	for _, r := range glass {
		if r.Sel.Name == stCard {
			gnames[stCard]++
		}
	}
	if gnames[stCard] < 2 {
		t.Errorf("стекло не переопределяет карточку: переопределений %d", gnames[stCard])
	}
}

func TestIcons(t *testing.T) {
	i, err := loadIcons()
	if err != nil {
		t.Fatal(err)
	}
	// Выборка по группам объявления: так пропущенное поле сразу видно.
	if i.play == nil || i.heart == nil || i.shuffle == nil || i.search == nil || i.sun == nil ||
		i.plus == nil || i.at == nil || i.note == nil || i.back == nil {
		t.Error("часть значков не загрузилась")
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0:00", 59 * time.Second: "0:59", 61 * time.Second: "1:01", 125 * time.Second: "2:05",
		-3 * time.Second: "0:00", 3661 * time.Second: "1:01:01",
	} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %s, want %s", d, got, want)
		}
	}
}

func TestCount(t *testing.T) {
	for n, want := range map[int]string{
		0: "0 треков", 1: "1 трек", 2: "2 трека", 4: "4 трека", 5: "5 треков", 11: "11 треков",
		12: "12 треков", 14: "14 треков", 21: "21 трек", 22: "22 трека", 111: "111 треков", 124: "124 трека",
		9999: "9999 треков", 10000: "10 000 треков", 35612: "35 612 треков", 1234567: "1 234 567 треков",
	} {
		if got := count(n, "трек", "трека", "треков"); got != want {
			t.Errorf("count(%d) = %s, want %s", n, got, want)
		}
	}
}

// Короткое название не трогается, длинное получает многоточие на границе
// слова — и всегда укладывается в отведённые строки.
func TestFitText(t *testing.T) {
	const width = shelfSide - 2*cardPad // поле текста карточки трека
	if got := fitText("Кино", width, cardTitleSize, 1); got != "Кино" {
		t.Errorf("короткое название изменилось: %q", got)
	}
	if got := fitText("ОРАНЖЕВОЕ СОЛНЦЕ (ТРИБЬЮТ ДЕНИСА МАЙДАНОВА)", width, cardTitleSize, 2); got != "ОРАНЖЕВОЕ СОЛНЦЕ…" {
		t.Errorf("длинное название = %q, ожидалось «ОРАНЖЕВОЕ СОЛНЦЕ…»", got)
	}
	// Одно длинное слово переносилось бы по буквам — режется как есть.
	if got := fitText("Оченьдлинноесловобезпробелов", width, cardTitleSize, 1); got != "Оченьдлинно…" {
		t.Errorf("длинное слово = %q", got)
	}
	// Суммарной ширины мало: три широких слова не ложатся на две строки —
	// третье уходит на третью. Укорачивание считает перенос по словам.
	if got := fitText("качели соловьи ночевать", width, cardTitleSize, 2); got != "качели соловьи…" {
		t.Errorf("перенос по словам = %q", got)
	}
	// Обрезаться перед последним словом нужно, только когда срез пришёлся на
	// его середину; на границе слова оно целиком остаётся под многоточием.
	live := "Пачка сигарет (Live"
	if !midWord(live, strings.Index(live, "ive")) || midWord(live, strings.Index(live, " (")) ||
		midWord("Пачка сигарет", len("Пачка сигарет")) {
		t.Error("midWord: середина слова, пробел и конец текста различаются неверно")
	}
	per := linePoints(width, cardTitleSize)
	if got := wraps("Пачка сигарет", per); got != 2 {
		t.Errorf("«Пачка сигарет» ложится на %d строк, ожидалось две: в строку карточки оно не помещается", got)
	}
	if got := wraps("ОРАНЖЕВОЕ СОЛНЦЕ", per); got != 2 {
		t.Errorf("два длинных слова легли на %d строк, ожидалось две", got)
	}

	samples := []string{"LOST ANGELES", "7Б Phonk Edition", "ICEGERGERT, A-THIS 52", " pulsebreaker ", "Чайф — Ой-йо (Live)", "Не виновен"}
	for _, s := range samples {
		for _, size := range []float32{cardTitleSize, cardTextSize, selectTitleSize, railTextSize} {
			for _, lines := range []int{1, 2} {
				got := fitText(s, width, size, lines)
				if n := wraps(got, linePoints(width, size)); n > lines {
					t.Errorf("fitText(%q, %d строк) = %q: ложится на %d строк", s, lines, got, n)
				}
			}
		}
	}
}
