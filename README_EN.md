English | [Русский](README.md)

<div align="center">

<img src="assets/icon-256.png" width="128" alt="Gramofon icon">

# Gramofon

**A Telegram music player** — all the music from your chats, channels
and «Favorites» in a regular desktop app.

[![Release](https://img.shields.io/github/v/release/DerDevel/gramofon?color=FA9000)](https://github.com/DerDevel/gramofon/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-FA9000)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev)

Written in Go on top of the [GOUI](https://github.com/golang-gui/goui) library.
No server involved: search, download and playback go directly to and from
your account over MTProto.

<img src="docs/demo.gif" width="720" alt="Gramofon in action">

</div>

| **Track menu** | **Living background and glass** |
|:---:|:---:|
| ![Track menu](docs/screenshots/track-menu.png) | ![Living background](docs/screenshots/home-dark.png) |

| **Playback queue** | **Search across Telegram** |
|:---:|:---:|
| ![Queue](docs/screenshots/queue.png) | ![Search](docs/screenshots/search.png) |
| **Library** | **Favorites** |
| ![Library](docs/screenshots/library.png) | ![Favorites](docs/screenshots/liked.png) |
| **Light theme** | **Settings** |
| ![Light theme](docs/screenshots/home-light.png) | ![Settings](docs/screenshots/settings-dark.png) |
| **Music channel catalog** | **Search inside the catalog** |
| ![Channel catalog](docs/screenshots/catalog-dark.png) | ![Catalog search](docs/screenshots/catalog-light.png) |

## Features

- **Music from Telegram** — your «Favorites», chats and channels: nothing to set up.
- **Search across Telegram** — by title and artist; results appear as you type.
- **Music channel catalog** — just under two hundred public channels from the [tlgrm.ru](https://tlgrm.ru/channels/music) and [tgreef.com](https://tgreef.com/channels/music-channels/) collections: search by name, `@username` or genre and add a channel as a source in one click — no need to know the channel's name beforehand.
- **No gaps** — the next track is prepared in advance, so transitions are instant.
- **Volume normalization** — quiet tracks louder, loud ones softer: channels stop jumping in volume (can be disabled in settings).
- **Shuffle with no repeats** — random order in rounds: a song won't play again until the whole queue has played; «Play next» sounds right after the current track.
- **Radio** — when the queue has played out, it continues with similar tracks: same artist and channel; «Play similar» lives in any track's menu.
- **Playback queue** — what's playing and what's next: hearts and one-click track switching.
- **Playlists and favorites** — your own lists and queue repeat.
- **Readable menus** — headings, sections and hints are set in distinct sizes and weights, separated by rules; long names don't wrap and aren't cut off — under the cursor the line scrolls by itself.
- **Global hotkeys** — assign combinations in settings and control the player from any app: `Ctrl+P`, `Shift+F7` or a single special key like `F9`.
- **Light and dark themes** — with a custom accent color.
- **Living background** — optional, in settings («Appearance → Background»): translucent drops in the accent color drift and merge behind the window's content.
- **Two languages** — Russian and English interface: switched in settings, follows the system by default.
- **Shelves your way** — horizontal scrolling by mouse wheel or by dragging (with a direction option).
- **Updates** — the app notices a fresh GitHub release by itself and offers to open its page; a download icon glows on the right of the header while the library is still fetching.
- **Listening broadcast** — the playing track lands in the «music» tab of your Telegram profile (can be disabled in settings).
- **One-click sharing** — any track lands in Telegram's «Saved Messages» from the track menu.
- **Track menu** — the «⋯» button on a row or a right-click anywhere on a row or a shelf card: play, play next, add to queue end, radio, forward to myself, add to playlist, favorites.
- **Desktop integration** — media keys and a media widget with cover art (MPRIS), a launcher with an icon.
- **Demo mode** — without Telegram API keys: fictional tracks and synthesized audio, just to look around.

## Installation

Download the archive for your architecture from the
[Releases](https://github.com/DerDevel/gramofon/releases/latest) page,
unpack and run:

```sh
tar xzf gramofon-*-linux-amd64.tar.gz
./gramofon
```

For macOS there are `darwin` archives (amd64 — Intel, arm64 — Apple Silicon)
containing a `Граммофон.app` bundle. The app is unsigned: on the first launch
right-click it and choose «Open», or allow it in System Settings → Privacy &
Security. Global hotkeys and the system media widget are unavailable on macOS.

On first launch the app registers itself in the applications menu — icon
and launcher. Afterwards you can start it from the dock like any other app.

Or build from source (requires [Go](https://go.dev) 1.27+):

```sh
git clone https://github.com/DerDevel/gramofon.git
cd gramofon
CGO_ENABLED=0 go build -o gramofon ./cmd/gramofon
```

## Signing in to Telegram

1. Get your `api_id` and `api_hash` at [my.telegram.org](https://my.telegram.org)
   (App configuration → Create application). These are personal developer keys —
   they are not included with the app.
2. Provide them either way:
   - in the login window — they will be stored in the settings on your computer;
   - via the `GRAMOFON_API_ID` and `GRAMOFON_API_HASH` environment variables.
3. Sign in with the QR code: point your phone's camera at it
   («Settings → Devices → Link Desktop Device» in the Telegram app).
   If your account has a two-step verification password, the app asks for it
   right after the scan.

The session is saved: you don't sign in again. Without keys the app starts
in demo mode.

## Keyboard shortcuts

Inside the window:

| Keys | Action |
|---|---|
| `Space` | pause / play |
| `Ctrl+→`, `Ctrl+←` | next / previous track |
| `Enter` | full search, submit forms |
| `Esc` | close the menu |

Global ones live in settings, under «Global keys»: click «Assign» and press
a combination in the capture window. `Ctrl`/`Alt`/`Super` + any key
(`Ctrl+P`, `Shift+F7`) and single special keys (`F9`, `Pause`, arrows) are
accepted; bare letters and digits are not, so they can't get in the way of
typing. A combination already taken by another program is rejected right away,
as is assigning the same combination twice.

Global combinations work even when the Gramofon window is out of focus.
Wayland sessions have an X11 limitation: keypresses arrive while any X11
app's window has focus (Gramofon itself counts); when a Wayland-native window
is focused, the keys stay silent. Media keys can't be captured in the window,
but you can put them into `settings.json` by hand (`AudioPlay`, `AudioNext`,
`VolumeDown`…).

An alternative with no settings at all — MPRIS commands to the running
player: `gramofon play-pause`, `gramofon next`, `gramofon prev`,
`gramofon stop` (these can be bound in the system keyboard settings too).

## Formats

MP3, FLAC, WAV, Ogg Vorbis, Ogg Opus and AAC (M4A) are supported. The decoders
are pure Go — the app never runs external programs like ffmpeg. A damaged or
disguised file cannot execute code: a broken stream loses its audio or seeking,
while the app keeps running. Tested on Linux (X11 and Wayland) and Windows.

## Support

If you enjoy Gramofon, you can support the development. TON network address
(TON and TON-network tokens only — don't send funds from other networks):

**`UQDXrumj6AhCpKKoM0nCejpgY4HneceN-esf55KkilkK7TeM`**

<p align="center">
  <img src="assets/donation-qr.png" width="200" alt="Donation QR code">
</p>

## License

[MIT](LICENSE)
