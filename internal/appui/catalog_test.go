package appui

import (
	"slices"
	"testing"

	"github.com/golang-gui/goui/ui"

	"gramofon/internal/channelcat"
	"gramofon/internal/domain"
	"gramofon/internal/library"
)

// TestCatalogRows: поиск по каталогу сужает список по названию, имени
// пользователя, описанию и рубрикам; пустой запрос показывает всех.
func TestCatalogRows(t *testing.T) {
	a := &App{catQuery: ui.MakeState(""), catChannels: []channelcat.Channel{
		{Username: "SPHDeep", Title: "Sound Park House Deep", Tags: []string{"Deep House"}},
		{Username: "tapokmusic", Title: "RADIO TAPOK", About: "рок-версии известных песен"},
		{Username: "Cloudberrysun", Title: "Морошковое солнце", Tags: []string{"Шансон", "Бард"}},
	}}
	for query, want := range map[string][]string{
		"":            {"SPHDeep", "tapokmusic", "Cloudberrysun"},
		"   ":         {"SPHDeep", "tapokmusic", "Cloudberrysun"},
		"DEEP house":  {"SPHDeep"},
		"@sphdeep":    {"SPHDeep"},
		"рок":         {"tapokmusic"},
		"шансон бард": {"Cloudberrysun"},
		"deep рок":    nil, // все слова должны найтись в одном канале
		"нет-такого":  nil,
	} {
		a.catQuery.Set(query)
		var got []string
		for _, ch := range a.catalogRows() {
			got = append(got, ch.Username)
		}
		if !slices.Equal(got, want) {
			t.Errorf("запрос %q: %v, надо %v", query, got, want)
		}
	}
	// Порядок каталога (по подписчикам) поиск не меняет.
	a.catQuery.Set("")
	if a.catalogRows()[0].Username != "SPHDeep" {
		t.Error("порядок каталога нарушен")
	}
}

// TestAddedSources: канал каталога считается добавленным, если он стоит в
// источниках — по ключу источника и по имени пользователя без учёта регистра.
func TestAddedSources(t *testing.T) {
	a := &App{libData: ui.MakeState(library.Data{Sources: []domain.Source{
		{ID: 777, Kind: domain.SourceSaved, Title: "Избранное"},
		{ID: 1361745070, Kind: domain.SourceChannel, Title: "Музика", Username: "MuzYka_Xmusix"},
	}})}
	added := a.addedSources()
	for _, key := range []string{"saved:777", "channel:1361745070", "muzyka_xmusix"} {
		if !added[key] {
			t.Errorf("%q должен считаться добавленным: %v", key, added)
		}
	}
	for _, key := range []string{"", "избранное", "muscarx"} {
		if added[key] {
			t.Errorf("%q не должен считаться добавленным", key)
		}
	}
}
