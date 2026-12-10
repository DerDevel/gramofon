package tgapi

import "testing"

// Каталог составляется из поиска каналов и «похожих»; музыкальное слово в
// названии — единственный признак, по которому канал туда попадает.
func TestIsMusicTitle(t *testing.T) {
	yes := []string{
		"Музыка", "MUSIC HITS", "Песни под гитару", "Треки дня", "New Songs",
		"Muzika", "Audio Library", "mp3 archive", "FLAC", "My Playlist", "Музыкальные инструменты",
	}
	for _, title := range yes {
		if !isMusicTitle(title) {
			t.Errorf("%q должен считаться музыкальным", title)
		}
	}
	no := []string{"Новости", "Кухонные рецепты", "Спорт", "Трейлеры к фильмам", "Путешествия", "Книги и аудиокниги"}
	for _, title := range no {
		if isMusicTitle(title) {
			t.Errorf("%q не должен считаться музыкальным", title)
		}
	}
}
