// Package update — проверка свежего релиза на GitHub. Один запрос при старте
// приложения; любая ошибка (нет сети, странный ответ) означает «проверка не
// удалась» и молча игнорируется: обновление — дело добровольное. Адрес
// запроса фиксированный, данные наружу не передаются.
package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// Page — страница релизов: её открывает кнопка в настройках.
	Page = "https://github.com/DerDevel/gramofon/releases/latest"
)

// api — тот же список в машинном виде (свежий релиз одним документом).
// Переменная ради тестов: они подставляют свой адрес.
var api = "https://api.github.com/repos/DerDevel/gramofon/releases/latest"

// Check спрашивает GitHub о свежем релизе и возвращает его номер, если он
// новее текущей версии.
func Check(ctx context.Context, current string) (latest string, newer bool) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := new(http.Client).Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		return "", false
	}
	tag := strings.TrimPrefix(strings.TrimSpace(body.TagName), "v")
	if tag == "" || !isNewer(tag, current) {
		return "", false
	}
	return tag, true
}

// isNewer сравнивает версии вида 0.3.6 покомпонентно; неполные номера — как
// «до конца младше» (0.4 новее 0.3.9).
func isNewer(tag, current string) bool {
	t := components(tag)
	c := components(current)
	if t == nil || c == nil {
		return false
	}
	for i := 0; i < len(t) || i < len(c); i++ {
		var a, b int
		if i < len(t) {
			a = t[i]
		}
		if i < len(c) {
			b = c[i]
		}
		if a != b {
			return a > b
		}
	}
	return false
}

// components разбирает номер версии; не цифры — разбор не удался.
func components(v string) []int {
	parts := strings.Split(v, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	return out
}
