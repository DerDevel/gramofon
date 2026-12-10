package tgapi

import (
	"context"
	"strings"
	"testing"

	"github.com/gotd/td/tgerr"
)

func TestAuthError(t *testing.T) {
	// Известные ответы — понятным текстом, код Telegram остаётся в скобках.
	for code, want := range map[string]string{
		"PHONE_NUMBER_INVALID": "не принял номер",
		"PHONE_CODE_INVALID":   "Неверный код",
		"API_ID_INVALID":       "не принял ключ приложения",
	} {
		got := authError(tgerr.New(400, code)).Error()
		if !strings.Contains(got, want) || !strings.HasSuffix(got, "("+code+")") {
			t.Errorf("%s: %q, want …%s… (%s)", code, got, want, code)
		}
	}
	if got := authError(tgerr.New(420, "FLOOD_WAIT_95")).Error(); got != "Слишком много попыток. Повторите через 1 мин 35 с (FLOOD_WAIT)" {
		t.Errorf("FLOOD_WAIT: %q", got)
	}
	if got := authError(tgerr.New(420, "FLOOD_WAIT_7200")).Error(); got != "Слишком много попыток. Повторите через 2 ч 0 мин (FLOOD_WAIT)" {
		t.Errorf("FLOOD_WAIT на часы: %q", got)
	}
	// Неизвестный ответ остаётся как есть: в нём и так есть код Telegram.
	unknown := tgerr.New(500, "SOMETHING_NEW")
	if got := authError(unknown); got != unknown {
		t.Errorf("неизвестный ответ заменён на %v", got)
	}
	if got := authError(context.DeadlineExceeded); got == nil || !strings.Contains(got.Error(), "не отвечает") {
		t.Errorf("таймаут: %v", got)
	}
	if got := authError(nil); got != nil {
		t.Errorf("без ошибки вернулось %v", got)
	}
}
