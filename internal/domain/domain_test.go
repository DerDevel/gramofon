package domain

import "testing"

func TestExt(t *testing.T) {
	cases := []struct {
		fileName, mime, want string
	}{
		{"Song.MP3", "audio/mpeg", ".mp3"},
		{"песня.flac", "audio/x-flac", ".flac"},
		{"track.флак", "audio/x-flac", ".flac"}, // не-ASCII расширение → по MIME
		{"noext", "audio/ogg", ".ogg"},          // без расширения → по MIME
		{"x.aacp", "audio/aacp", ".aacp"},
		{"a.bin", "audio/x-wav; codecs=1", ".bin"},     // неизвестный MIME → оставить имя
		{`C:\Музыка\песня.wav`, "audio/x-wav", ".wav"}, // Windows-путь
		{"name.abcdefghij", "audio/mpeg", ".mp3"},      // слишком длинное «расширение»
		{"name.with.dots", "", ".dots"},
	}
	for _, c := range cases {
		track := Track{FileName: c.fileName, MIME: c.mime}
		if got := track.Ext(); got != c.want {
			t.Errorf("%q (%s): got %q, want %q", c.fileName, c.mime, got, c.want)
		}
	}
}

func TestDisplayTitle(t *testing.T) {
	cases := []struct {
		track Track
		want  string
	}{
		{Track{Title: "Северный свет", FileName: "01.mp3"}, "Северный свет"},
		{Track{FileName: "01 - Волна.mp3"}, "01 - Волна"},
		{Track{FileName: "noext"}, "noext"},
		{Track{}, "Без названия"},
	}
	for _, c := range cases {
		if got := c.track.DisplayTitle(); got != c.want {
			t.Errorf("%q: got %q, want %q", c.track.FileName, got, c.want)
		}
	}
}

func TestDisplayArtist(t *testing.T) {
	track := Track{Source: Source{Title: "Музыка в чате"}}
	if got := track.DisplayArtist(); got != "Музыка в чате" {
		t.Errorf("fallback to source: got %q", got)
	}
	track.Artist = "Кино"
	if got := track.DisplayArtist(); got != "Кино" {
		t.Errorf("artist: got %q", got)
	}
	track = Track{}
	if got := track.DisplayArtist(); got != "Неизвестный исполнитель" {
		t.Errorf("fallback: got %q", got)
	}
}

func TestKeys(t *testing.T) {
	a := Source{ID: 42, Kind: SourceChannel}
	b := Source{ID: 42, Kind: SourceChat}
	if a.Key() == b.Key() {
		t.Fatal("разные типы диалогов не должны давать один ключ")
	}
	if NewTrackID(7) != "d7" {
		t.Fatalf("NewTrackID: %q", NewTrackID(7))
	}
}
