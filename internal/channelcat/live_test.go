//go:build live

package channelcat

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestLiveFetch — прогон против настоящих сайтов (go test -tags live -run
// TestLiveFetch -v): показывает, что разметка подборок не поменялась. В
// обычный прогон не входит — зависит от сети.
func TestLiveFetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start, steps := time.Now(), 0
	channels, err := Fetch(ctx, func(partial []Channel) {
		steps++
		fmt.Printf("  %5.1f с: %d каналов\n", time.Since(start).Seconds(), len(partial))
	})
	fmt.Printf("итог: %d каналов за %.1f с, докладов о прогрессе %d, ошибка: %v\n",
		len(channels), time.Since(start).Seconds(), steps, err)
	sites := map[string]int{}
	for i, ch := range channels {
		sites[ch.Site]++
		fmt.Printf("%3d %-6s %8d @%-22s %s %v\n", i+1, ch.Site, ch.Subscribers, ch.Username, ch.Title, ch.Tags)
	}
	fmt.Printf("по сайтам: %v\n", sites)
	if len(channels) < 50 {
		t.Errorf("каналов слишком мало: %d", len(channels))
	}
	if err != nil {
		t.Errorf("каталог загрузился не полностью: %v", err)
	}
}
