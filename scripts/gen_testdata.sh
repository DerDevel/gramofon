#!/usr/bin/env bash
# Пересоздаёт аудиофикстуры internal/audio/testdata. Нужен ffmpeg с кодеками
# libmp3lame, flac, libvorbis и libopus. Сами файлы добавлены в репозиторий —
# скрипт требуется, только если их нужно перегенерировать.
#
# Каждый файл — тон 440 Гц амплитудой 0,6: тесты проверяют частоту и громкость
# после декодирования, перемотки и приведения к формату устройства.
set -euo pipefail
cd "$(dirname "$0")/.."
out=internal/audio/testdata

# tone <частота дискретизации> <mono|stereo> <файл> <опции кодека…> — двухсекундный тон.
# aevalsrc задаёт амплитуду напрямую: у источника sine она фиксирована и мала,
# а расширение моно в стерео меняет громкость.
tone() {
	local rate=$1 layout=$2 name=$3 channels=2
	[ "$layout" = mono ] && channels=1
	shift 3
	ffmpeg -v error -y -f lavfi -i "aevalsrc=0.6*sin(2*PI*440*t):s=${rate}:d=2:c=${layout}" \
		-ac "$channels" "$@" "$out/$name"
}

tone 44100 stereo tone-cbr-44k.mp3 -c:a libmp3lame -b:a 128k
tone 44100 stereo tone-vbr-44k.mp3 -c:a libmp3lame -q:a 5
tone 48000 stereo tone-cbr-48k.mp3 -c:a libmp3lame -b:a 128k
tone 44100 stereo tone-16-44k.flac -c:a flac -sample_fmt s16
tone 96000 stereo tone-24-96k.flac -c:a flac -sample_fmt s32
tone 44100 mono tone-mono-44k.wav -c:a pcm_s16le
tone 48000 stereo tone-24-48k.wav -c:a pcm_s24le
tone 44100 stereo tone-44k.wav -c:a pcm_s16le
tone 22050 mono tone-f32mono-22k.wav -c:a pcm_f32le
tone 44100 stereo tone-44k.ogg -c:a libvorbis -q:a 4
tone 48000 stereo tone-48k.opus -c:a libopus
tone 48000 mono tone-mono-48k.opus -c:a libopus
tone 48000 stereo tone-opus-48k.ogg -c:a libopus
tone 44100 stereo tone-44k.m4a -c:a aac -b:a 128k

head -c 4096 /dev/urandom > "$out/random.bin"
echo "фикстуры записаны в $out"
