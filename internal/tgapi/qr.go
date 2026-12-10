package tgapi

import (
	"context"
	"image"
	"image/draw"

	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tgerr"
	"rsc.io/qr"
)

// qrModule — сторона одного модуля кода в пикселях.
const qrModule = 6

// qrPicture рисует код на белом поле: вокруг — quiet-зона в четыре модуля,
// без неё камера телефона читает код с экрана плохо. Модуль 6 px: код
// получается около 250 px и помещается в карточку входа на невысоком экране.
func qrPicture(code *qr.Code) image.Image {
	const border = 4
	module := qrModule
	size := (code.Size + 2*border) * module
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				r := image.Rect((x+border)*module, (y+border)*module, (x+border+1)*module, (y+border+1)*module)
				draw.Draw(img, r, image.Black, image.Point{}, draw.Src)
			}
		}
	}
	return img
}

// LoginQR входит по QR-коду: show получает картинку с кодом — она обновляется,
// когда срок кода истекает. Вызов блокируется, пока код не отсканируют и не
// подтвердят в Telegram, либо до отмены ctx. ErrPasswordNeeded — у аккаунта
// облачный пароль, его нужно ввести отдельным шагом.
func (t *Telegram) LoginQR(ctx context.Context, show func(image.Image) error) error {
	// О сканировании сообщает обновление updateLoginToken: регистрируем
	// приёмник в диспетчере клиента.
	loggedIn := qrlogin.OnLoginToken(t.updates)
	_, err := t.client.QR().Auth(ctx, loggedIn, func(_ context.Context, token qrlogin.Token) error {
		code, err := qr.Encode(token.URL(), qr.M)
		if err != nil {
			return err
		}
		return show(qrPicture(code))
	})
	if tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
		return ErrPasswordNeeded
	}
	return authError(err)
}
