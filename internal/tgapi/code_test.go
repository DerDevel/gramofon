package tgapi

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestCodeInfo(t *testing.T) {
	// От канала зависит подсказка на экране: «смотрите в приложение» и
	// «вам позвонят» — разные действия для человека.
	for sent, want := range map[tg.AuthSentCodeTypeClass]struct {
		via    CodeVia
		length int
		detail string
	}{
		&tg.AuthSentCodeTypeApp{Length: 5}:                                 {CodeApp, 5, ""},
		&tg.AuthSentCodeTypeSMS{Length: 5}:                                 {CodeSMS, 5, ""},
		&tg.AuthSentCodeTypeCall{Length: 5}:                                {CodeCall, 5, ""},
		&tg.AuthSentCodeTypeFlashCall{Pattern: "+99xxxxxxxx5"}:             {CodeFlashCall, 0, ""},
		&tg.AuthSentCodeTypeMissedCall{Prefix: "+99123", Length: 2}:        {CodeMissedCall, 2, "+99123"},
		&tg.AuthSentCodeTypeFragmentSMS{URL: "https://fragment.com"}:       {CodeFragment, 0, ""},
		&tg.AuthSentCodeTypeEmailCode{EmailPattern: "a***@b.c", Length: 6}: {CodeEmail, 6, "a***@b.c"},
		&tg.AuthSentCodeTypeSetUpEmailRequired{}:                           {CodeEmailSetup, 0, ""},
		&tg.AuthSentCodeTypeSMSPhrase{Beginning: "слово"}:                  {CodeSMS, 0, ""},
	} {
		info, err := codeInfo(&tg.AuthSentCode{Type: sent, PhoneCodeHash: "hash"})
		if err != nil {
			t.Fatalf("%T: %v", sent, err)
		}
		if info.Via != want.via || info.Length != want.length || info.Detail != want.detail || info.Hash != "hash" {
			t.Errorf("%T: %+v, want канал %v, длина %d, уточнение %q", sent, info, want.via, want.length, want.detail)
		}
	}
	// Повтор возможен, только если сервер назвал следующий канал: иначе
	// кнопка «прислать ещё раз» обещала бы то, что Telegram не сделает.
	if info, err := codeInfo(&tg.AuthSentCode{Type: &tg.AuthSentCodeTypeSMS{}, NextType: &tg.AuthCodeTypeCall{}}); err != nil || !info.Resend {
		t.Errorf("со следующим каналом: %v, %+v", err, info)
	}
	if info, err := codeInfo(&tg.AuthSentCode{Type: &tg.AuthSentCodeTypeApp{}}); err != nil || info.Resend {
		t.Errorf("без следующего канала: %v, %+v", err, info)
	}
	// Не код, а другой ответ сервера — вход уже выполнен или нужен платный код.
	for sent, name := range map[tg.AuthSentCodeClass]string{
		&tg.AuthSentCodeSuccess{}: "успех без кода", &tg.AuthSentCodePaymentRequired{}: "платный код",
	} {
		if _, err := codeInfo(sent); err == nil {
			t.Errorf("%s: ожидается ошибка", name)
		}
	}
	// Хеш может отсутствовать в ответе на повтор: тогда остаётся прежний.
	if info, err := codeInfo(&tg.AuthSentCode{Type: &tg.AuthSentCodeTypeSMS{}}); err != nil || info.Hash != "" || info.Via != CodeSMS {
		t.Errorf("ответ без хеша: %v, %+v", err, info)
	}
	if info, err := codeInfo(&tg.AuthSentCode{}); err != nil || info.Via != CodeUnknown {
		t.Errorf("ответ без типа: %v, %+v", err, info)
	}
}
