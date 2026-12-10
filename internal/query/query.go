// Package query — разбор поискового запроса и сравнение его с названием трека.
// Нужен и службе поиска, и демо-шлюзу, поэтому не зависит ни от того, ни от другого.
package query

import (
	"strings"
	"unicode"
)

// Tokens разбивает запрос на слова в нижнем регистре.
func Tokens(q string) []string {
	return strings.Fields(strings.ToLower(strings.TrimSpace(q)))
}

// Match оценивает, насколько поля соответствуют всем словам запроса.
// Поля перечислены по важности: первое — самое важное. 0 — какое-то слово
// не найдено ни в одном поле; чем больше результат, тем точнее совпадение.
func Match(tokens, fields []string) int {
	lower := make([]string, len(fields))
	for i, f := range fields {
		lower[i] = strings.ToLower(f)
	}
	return MatchLower(tokens, lower)
}

// MatchLower — то же для полей, уже приведённых к нижнему регистру (слова
// запроса Tokens тоже приводит). Индекс хранит поля такими, и приводить их
// заново на десятках тысяч треков стоило бы больше самого поиска — особенно
// на кириллице, где Strings.ToLower идёт по рунам.
func MatchLower(tokens, fields []string) int {
	total := 0
	for _, tok := range tokens {
		best := 0
		for i, f := range fields {
			best = max(best, (len(fields)-i)*matchLevel(f, tok))
		}
		if best == 0 {
			return 0
		}
		total += best
	}
	return total
}

// matchLevel: 3 — поле начинается со слова, 2 — слово начинает одно из слов поля,
// 1 — слово встречается внутри.
func matchLevel(field, tok string) int {
	switch {
	case strings.HasPrefix(field, tok):
		return 3
	case !strings.Contains(field, tok):
		return 0 // быстрый отсев: большинству треков запрос не встречается вовсе
	case wordPrefix(field, tok):
		return 2
	}
	return 1
}

// wordPrefix сообщает, начинается ли какое-то из слов поля с tok.
func wordPrefix(field, tok string) bool {
	start := true
	for i, r := range field {
		if start && strings.HasPrefix(field[i:], tok) {
			return true
		}
		start = unicode.IsSpace(r)
	}
	return false
}
