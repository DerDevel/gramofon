package tgapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gotd/td/tgerr"
)

// authMessages переводит ответы Telegram о входе на человеческий язык.
var authMessages = map[string]string{
	"PHONE_NUMBER_INVALID":              "Telegram не принял номер. Нужен международный формат: +7 900 123-45-67",
	"PHONE_NUMBER_FLOOD":                "Слишком много попыток входа на этот номер. Подождите — обычно не дольше суток",
	"PHONE_NUMBER_BANNED":               "Номер заблокирован в Telegram",
	"PHONE_NUMBER_APP_SIGNUP_FORBIDDEN": "Номер не зарегистрирован в Telegram, а регистрация через сторонние приложения запрещена — сначала войдите в официальном приложении",
	"SEND_CODE_UNAVAILABLE":             "Telegram отправляет код на этот номер только сообщением в приложении Telegram — другим способом не может. Проверьте чат «Telegram» на телефоне или войдите по QR-коду",
	"PHONE_CODE_INVALID":                "Неверный код. Сверьте его с сообщением от Telegram и попробуйте ещё раз",
	"PHONE_CODE_EXPIRED":                "Код устарел. Вернитесь назад и запросите новый",
	"PHONE_CODE_HASH_EMPTY":             "Код устарел. Вернитесь назад и запросите новый",
	"PASSWORD_HASH_INVALID":             "Неверный облачный пароль",
	"API_ID_INVALID":                    "Telegram не принял ключ приложения: сверьте api_id и api_hash на my.telegram.org",
	"API_ID_PUBLISHED_FLOOD":            "Этот ключ приложения используют слишком многие. Создайте личный на my.telegram.org",
	"AUTH_RESTART":                      "Вход прерван. Начните заново с номера телефона",
}

// authError заменяет известные ответы Telegram понятным текстом; код ошибки
// остаётся в скобках — по нему видно, что именно ответил сервер.
func authError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("Telegram не отвечает. Проверьте подключение к интернету")
	}
	if d, ok := tgerr.AsFloodWait(err); ok {
		return fmt.Errorf("Слишком много попыток. Повторите через %s (FLOOD_WAIT)", waitText(d))
	}
	rpc, ok := tgerr.As(err)
	if !ok {
		return err
	}
	if msg := authMessages[rpc.Type]; msg != "" {
		return fmt.Errorf("%s (%s)", msg, rpc.Type)
	}
	return err
}

// FloodError — Telegram просит подождать до следующего запроса. RetryAfter
// читает индекс музыки, чтобы выдержать паузу.
type FloodError struct{ After time.Duration }

func (e *FloodError) Error() string {
	return fmt.Sprintf("Слишком много запросов. Повторите через %s (FLOOD_WAIT)", waitText(e.After))
}

func (e *FloodError) RetryAfter() time.Duration { return e.After }

// flood заменяет ответ FLOOD_WAIT ошибкой с временем ожидания.
func flood(err error) error {
	if d, ok := tgerr.AsFloodWait(err); ok {
		return &FloodError{After: d}
	}
	return err
}

func waitText(d time.Duration) string {
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0:
		return fmt.Sprintf("%d ч %d мин", h, m)
	case m > 0 && s > 0:
		return fmt.Sprintf("%d мин %d с", m, s)
	case m > 0:
		return fmt.Sprintf("%d мин", m)
	}
	return fmt.Sprintf("%d с", s)
}
