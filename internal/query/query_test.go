package query

import (
	"slices"
	"testing"
)

func TestTokens(t *testing.T) {
	for in, want := range map[string][]string{
		"  Кино   ПАЧКА  сигарет ": {"кино", "пачка", "сигарет"},
		"":    nil,
		"   ": nil,
	} {
		if got := Tokens(in); !slices.Equal(got, want) {
			t.Errorf("Tokens(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatch(t *testing.T) {
	fields := []string{"Кино — Пачка сигарет", "Виктор Цой"}
	cases := []struct {
		tokens []string
		want   int
	}{
		{[]string{"кино"}, 2 * 3},            // название начинается со слова
		{[]string{"пачка"}, 2 * 2},           // слово внутри названия
		{[]string{"сигаре"}, 2 * 2},          // начало слова
		{[]string{"ачка"}, 2 * 1},            // внутри слова
		{[]string{"цой"}, 1 * 2},             // по исполнителю
		{[]string{"кино", "цой"}, 2*3 + 1*2}, // оба слова
		{[]string{"кино", "аквариум"}, 0},    // одного слова нет
		{nil, 0},                // пустой запрос — нейтрально
		{[]string{"the"}, 0},    // нет ни в одном поле
		{[]string{"pachka"}, 0}, // другая раскладка не угадывается
	}
	for _, c := range cases {
		if got := Match(c.tokens, fields); got != c.want {
			t.Errorf("Match(%q) = %d, want %d", c.tokens, got, c.want)
		}
	}
}
