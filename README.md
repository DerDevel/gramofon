[English](README_EN.md) | **Русский**

<div align="center">

<img src="assets/icon-256.png" width="128" alt="Значок Граммофона">

# Граммофон

**Плеер музыки из Telegram** — вся музыка из ваших диалогов, каналов
и «Избранного» в обычном приложении на рабочем столе.

[![Release](https://img.shields.io/github/v/release/DerDevel/gramofon?label=%D0%B2%D0%B5%D1%80%D1%81%D0%B8%D1%8F&color=FA9000)](https://github.com/DerDevel/gramofon/releases/latest)
[![License: MIT](https://img.shields.io/badge/%D0%BB%D0%B8%D1%86%D0%B5%D0%BD%D0%B7%D0%B8%D1%8F-MIT-FA9000)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev)

Написан на Go по библиотеке [GOUI](https://github.com/golang-gui/goui).
Сервер не нужен: поиск, загрузка и воспроизведение идут напрямую
с вашего аккаунта по протоколу MTProto.

</div>

| Главная | Очередь воспроизведения |
|:---:|:---:|
| ![Главная](docs/screenshots/home-dark.png) | ![Очередь](docs/screenshots/queue.png) |
| **Поиск по всему Telegram** | **Медиатека** |
| ![Поиск](docs/screenshots/search.png) | ![Медиатека](docs/screenshots/library.png) |
| **Светлая тема** | **Настройки** |
| ![Светлая тема](docs/screenshots/home-light.png) | ![Настройки](docs/screenshots/settings-dark.png) |

## Возможности

- **Музыка из Telegram** — «Избранное», ваши диалоги и каналы: ничего добавлять не нужно.
- **Поиск по всему Telegram** — по названию и исполнителю; результаты появляются уже во время набора.
- **Без пауз** — следующий трек готовится заранее, переходы между треками мгновенные.
- **Очередь** — что играет и что дальше: сердечки, переход к любому треку в один клик.
- **Плейлисты и «Любимое»** — свои списки, перемешивание, повтор.
- **Светлая и тёмная тема** — со своим акцентным цветом.
- **Рабочий стол** — медиа-клавиши и виджет с обложкой (MPRIS), launcher со значком.
- **Демо-режим** — без ключей Telegram: вымышленные треки и синтезированный звук, чтобы посмотреть интерфейс.

## Установка

Скачайте архив для вашей архитектуры со страницы
[Releases](https://github.com/DerDevel/gramofon/releases/latest), распакуйте и запустите:

```sh
tar xzf gramofon-*-linux-amd64.tar.gz
./gramofon
```

При первом запуске приложение пропишет себя в меню приложений — значок и launcher.
Потом его можно запускать из дока, как любую программу.

Либо соберите из исходников (нужен [Go](https://go.dev) 1.27+):

```sh
git clone https://github.com/DerDevel/gramofon.git
cd gramofon
CGO_ENABLED=0 go build -o gramofon ./cmd/gramofon
```

## Вход в Telegram

1. Получите `api_id` и `api_hash` на [my.telegram.org](https://my.telegram.org)
   (App configuration → Create application) — это личные ключи разработчика,
   в приложение они не входят.
2. Укажите их одним из способов:
   - в окне входа — сохранятся в настройках на вашем компьютере;
   - переменными окружения `GRAMOFON_API_ID` и `GRAMOFON_API_HASH`.
3. Войдите по номеру телефона (код придёт в приложение Telegram) или по QR-коду
   («Настройки → Устройства → Подключить устройство» на телефоне).
   С облачным паролем приложение попросит его вслед за кодом.

Сессия сохраняется: повторный вход не нужен. Без ключей приложение стартует
в демо-режиме.

## Горячие клавиши

| Клавиши | Действие |
|---|---|
| `Space` | пауза / играть |
| `Ctrl+→`, `Ctrl+←` | следующий / предыдущий трек |
| `Enter` | полный поиск, отправка форм |
| `Esc` | закрыть меню |

## Форматы

Проигрываются MP3, FLAC, WAV и Ogg Vorbis. M4A/AAC и Opus не декодируются:
приложение не запускает внешних программ вроде ffmpeg и пользуется только
библиотеками на чистом Go. Проверено на Linux (X11 и Wayland).

## Поддержать

Если Граммофон вам нравится, можно поддержать разработку. Адрес в сети TON
(подойдут TON и токены сети TON — не переводите средства в других сетях):

**`UQDXrumj6AhCpKKoM0nCejpgY4HneceN-esf55KkilkK7TeM`**

<p align="center">
  <img src="assets/donation-qr.png" width="200" alt="QR-код для перевода">
</p>

## Лицензия

[MIT](LICENSE)
