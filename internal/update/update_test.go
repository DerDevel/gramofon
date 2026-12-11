package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCheck сравнивает свежий релиз с текущей версией на тестовом сервере:
// ответ GitHub повторяется, но адрес — локальный.
func TestCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "" {
			t.Error("запрос без Accept")
		}
		if r.URL.Path == "/404" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"tag_name": "v0.4.1"}`))
	}))
	defer srv.Close()
	api = srv.URL

	if latest, newer := Check(context.Background(), "0.3.6"); !newer || latest != "0.4.1" {
		t.Errorf("Check(0.3.6) = %q, %v; ожидалось 0.4.1, true", latest, newer)
	}
	if _, newer := Check(context.Background(), "0.4.1"); newer {
		t.Error("та же версия не должна предлагать обновление")
	}
	if _, newer := Check(context.Background(), "0.5.0"); newer {
		t.Error("новее свежего релиза — обновление не предлагается")
	}

	api = srv.URL + "/404"
	if _, newer := Check(context.Background(), "0.3.6"); newer {
		t.Error("ошибка сети должна молча означать «проверка не удалась»")
	}
}

func TestIsNewer(t *testing.T) {
	for _, test := range []struct {
		tag, current string
		want         bool
	}{
		{"0.4.0", "0.3.6", true},
		{"0.3.7", "0.3.6", true},
		{"0.3.6", "0.3.6", false},
		{"0.3.5", "0.3.6", false},
		{"0.4", "0.3.9", true},
		{"1.0.0", "0.9.9", true},
		{"0.4.0.1", "0.4.0", true},
		{"не-версия", "0.3.6", false},
		{"", "0.3.6", false},
	} {
		if got := isNewer(test.tag, test.current); got != test.want {
			t.Errorf("isNewer(%q, %q) = %v, want %v", test.tag, test.current, got, test.want)
		}
	}
}
