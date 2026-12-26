package covers

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gramofon/internal/cache"
	"gramofon/internal/domain"
	"gramofon/internal/tgapi"
)

// TestDiskCacheRoundTrip: найденная обложка сохраняется рядом с профилем и
// отдаётся с диска минуя Telegram; запас чистится по старшинству, и свежая
// обложка вытеснения не переживает.
func TestDiskCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c, err := cache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(func() tgapi.Gateway { return nil }, c, dir)
	tr := domain.Track{ID: "d1"}
	img := Generate("Кино · Пачка сигарет")
	s.save(tr, img)
	got := s.fromDisk(tr)
	if got == nil || got.Bounds().Size() != img.Bounds().Size() {
		t.Fatalf("обложка с диска не вернулась или не та")
	}
	// Переполняем запас «старыми» файлами — чистка оставляет последние.
	old := time.Now().Add(-time.Hour)
	for i := range coverKeep + 5 {
		name := filepath.Join(dir, fmt.Sprintf("old%03d.png", i))
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, old, old); err != nil {
			t.Fatal(err)
		}
	}
	s.trim(dir)
	files := 0
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".png" {
			files++
		}
	}
	if files > coverKeep {
		t.Errorf("после чистки %d файлов, предел %d", files, coverKeep)
	}
	if s.fromDisk(tr) == nil {
		t.Error("свежая обложка не должна вытесняться")
	}
}
