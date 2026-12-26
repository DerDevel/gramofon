// Package tgapi — всё, что плееру нужно от Telegram: вход, диалоги, поиск
// музыки, загрузка файлов. Gateway — интерфейс; Telegram реализует его через
// MTProto-библиотеку gotd/td, Demo — вымышленными треками без сети.
//
// Голосовые сообщения не попадают в плеер ни при каком шлюзе: для этого
// поиск идёт с серверным фильтром Music, а каждый документ дополнительно
// проверяется musicAttribute (см. convert.go).
package tgapi

import (
	"context"
	"errors"
	"image"
	"io"

	"gramofon/internal/domain"
)

var (
	ErrNotAuthorized  = errors.New("нужно войти в Telegram")
	ErrPasswordNeeded = errors.New("у аккаунта установлен облачный пароль")
	ErrNotFound       = errors.New("не найдено")
	ErrNoThumb        = errors.New("обложки нет")
	ErrNoAvatar       = errors.New("фотографии профиля нет")
	ErrDemo           = errors.New("демо-режим: подключите Telegram в настройках")
)

// CodeVia — канал, которым Telegram отправил код входа; выбирает его сервер.
type CodeVia int

const (
	CodeUnknown    CodeVia = iota // канал не распознан
	CodeApp                       // сообщение от Telegram в приложении
	CodeSMS                       // SMS на номер
	CodeCall                      // звонок: код продиктуют
	CodeFlashCall                 // звонок, который телефон принимает сам
	CodeMissedCall                // звонок-сброс: код — последние цифры номера
	CodeFragment                  // анонимный номер Fragment: код приходит в Fragment
	CodeEmail                     // почта, заданная для входа
	CodeEmailSetup                // сервер требует сначала задать почту для входа
)

// CodeInfo — как Telegram отправил код входа.
type CodeInfo struct {
	Hash   string
	Via    CodeVia
	Length int    // сколько цифр в коде
	Resend bool   // сервер готов прислать код ещё раз другим каналом
	Detail string // начало номера, с которого придёт звонок-сброс, либо почта
}

// Gateway — источник музыки для плеера.
type Gateway interface {
	// Self возвращает имя вошедшего пользователя или ErrNotAuthorized.
	Self(ctx context.Context) (string, error)
	SendCode(ctx context.Context, phone string) (CodeInfo, error)
	// ResendCode просит код ещё раз — сервер отправит его следующим каналом.
	ResendCode(ctx context.Context, phone, hash string) (CodeInfo, error)
	// LoginQR входит по QR-коду: show получает картинку, вызов ждёт, пока код
	// отсканируют; ErrPasswordNeeded — нужен облачный пароль.
	LoginQR(ctx context.Context, show func(image.Image) error) error
	// SignIn завершает вход по коду; ErrPasswordNeeded — нужен облачный пароль.
	SignIn(ctx context.Context, phone, code, hash string) error
	Password(ctx context.Context, password string) error
	LogOut(ctx context.Context) error
	// Avatar возвращает фотографию профиля (JPEG) или ErrNoAvatar.
	Avatar(ctx context.Context) ([]byte, error)

	// Dialogs — «Избранное» и диалоги пользователя.
	Dialogs(ctx context.Context) ([]domain.Source, error)
	// Resolve находит публичный канал или чат по @username.
	Resolve(ctx context.Context, username string) (domain.Source, error)
	// SearchGlobal ищет музыку по всему Telegram.
	SearchGlobal(ctx context.Context, query string, limit int) ([]domain.Track, error)
	// SearchIn ищет музыку в одном источнике по серверу: запрос сопоставляется
	// с текстом поста, поэтому им находится не всё.
	SearchIn(ctx context.Context, src domain.Source, query string, limit int) ([]domain.Track, error)
	// MusicPage выкачивает музыку источника страницами, от новых к старым;
	// next — точка продолжения, 0 — музыка кончилась.
	MusicPage(ctx context.Context, src domain.Source, offsetID, limit int) (tracks []domain.Track, next int, err error)
	// Catalog находит публичные музыкальные каналы для поиска без добавления
	// источников; seeds — каналы пользователя, по которым подбираются «похожие».
	Catalog(ctx context.Context, seeds []domain.Source) ([]domain.Source, error)

	// Fetch скачивает файл трека в dst — по частям и не обязательно по порядку:
	// так кэш начинает playback с того, что уже пришло.
	Fetch(ctx context.Context, t domain.Track, dst io.WriterAt) error
	// Thumb возвращает миниатюру обложки (JPEG) или ErrNoThumb.
	Thumb(ctx context.Context, t domain.Track) ([]byte, error)
	// SaveMusic добавляет трек во вкладку «музыка» профиля — так в профиле
	// видно, что играет сейчас.
	SaveMusic(ctx context.Context, t domain.Track) error
	// Forward пересылает трек в «Избранные сообщения» — поделиться в один клик.
	Forward(ctx context.Context, t domain.Track) error
	// ReportListen сообщает серверу накопленное время прослушивания трека —
	// трансляция «слушает сейчас».
	ReportListen(ctx context.Context, t domain.Track, seconds int) error
	Close() error
}

// IsUnauthorized отличает «нет входа» от сетевых и иных ошибок.
func IsUnauthorized(err error) bool { return errors.Is(err, ErrNotAuthorized) }
