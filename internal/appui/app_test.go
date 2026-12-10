package appui

import (
	"strings"
	"testing"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/cache"
	"gramofon/internal/player"
	"gramofon/internal/settings"
	"gramofon/internal/tgapi"
)

// Подсказка на шаге кода говорит, куда смотреть, — по каналу, который выбрал Telegram.
func TestCodeHint(t *testing.T) {
	for via, want := range map[tgapi.CodeVia]string{
		tgapi.CodeApp:        "в вашем приложении",
		tgapi.CodeSMS:        "по SMS на +37525",
		tgapi.CodeCall:       "позвонят на +37525",
		tgapi.CodeFlashCall:  "поступит звонок",
		tgapi.CodeMissedCall: "2 последние цифры",
		tgapi.CodeFragment:   "Fragment",
		tgapi.CodeEmail:      "на почту a@b.c",
		tgapi.CodeEmailSetup: "задать почту",
	} {
		if got := codeHint("+37525", tgapi.CodeInfo{Via: via, Length: 2, Detail: "a@b.c"}); !strings.Contains(got, want) {
			t.Errorf("канал %v: %q, want …%s…", via, got, want)
		}
	}
	if got := codeHint("+37525", tgapi.CodeInfo{}); !strings.Contains(got, "+37525") {
		t.Errorf("неизвестный канал: %q — номер должен остаться в подсказке", got)
	}
}

// fakeOutput — звуковое устройство, которое запоминает только громкость.
type fakeOutput struct{ volume float64 }

func (*fakeOutput) OnEnded(func(player.End)) {}
func (*fakeOutput) SetSource(audio.Stream)   {}
func (*fakeOutput) SetNext(audio.Stream)     {}
func (*fakeOutput) Play()                    {}
func (*fakeOutput) Pause()                   {}
func (*fakeOutput) Playing() bool            { return false }
func (*fakeOutput) Position() time.Duration  { return 0 }
func (*fakeOutput) Seek(time.Duration) error { return nil }
func (o *fakeOutput) SetVolume(v float64)    { o.volume = v }
func (*fakeOutput) Close() error             { return nil }

// Подписка на настройки приносит только изменения: без применения
// сохранённых при старте плеер каждый раз начинал на громкости по умолчанию,
// без повтора и перемешивания.
func TestApplySettings(t *testing.T) {
	out := &fakeOutput{}
	files, err := cache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{player: player.New(nil, nil, out), cache: files}
	defer a.player.Close()

	saved := settings.Settings{Theme: settings.ThemeSystem, Accent: settings.Presets[0], Volume: .25, Repeat: int(player.RepeatAll), Shuffle: true}
	a.lastSettings = saved
	a.applySettings(saved)

	got := a.player.Status()
	if got.Volume != .25 || got.Repeat != player.RepeatAll || !got.Shuffle {
		t.Errorf("плеер получил громкость %.2f, повтор %v, перемешивание %v", got.Volume, got.Repeat, got.Shuffle)
	}
	if out.volume != .25 {
		t.Errorf("устройству передана громкость %v", out.volume)
	}
}
