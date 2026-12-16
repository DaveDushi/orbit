#!/usr/bin/env bash
# Two spoken WAVs for scripts/huddles/notes-e2e.ts, made with ffmpeg's flite text-to-speech (no network):
#   notes-e2e-voices.sh <folder>   → <folder>/ada.wav, <folder>/ben.wav (48 kHz mono 16-bit, sentences with pauses)
set -euo pipefail
dir=$1
mkdir -p "$dir"
say() { # say <voice> <out> <sentence>…
  local voice=$1 out=$2; shift 2
  local parts=() i=0
  for sentence in "$@"; do
    printf '%s' "$sentence" > "$dir/line.txt"
    ffmpeg -hide_banner -loglevel error -y -f lavfi -i "flite=textfile=$dir/line.txt:voice=$voice" -ar 48000 -ac 1 "$dir/part$i.wav"
    ffmpeg -hide_banner -loglevel error -y -f lavfi -i anullsrc=r=48000:cl=mono -t 1.5 "$dir/pause$i.wav"
    parts+=("$dir/part$i.wav" "$dir/pause$i.wav"); i=$((i + 1))
  done
  ffmpeg -hide_banner -loglevel error -y $(printf -- '-i %s ' "${parts[@]}") -filter_complex "concat=n=${#parts[@]}:v=0:a=1" -ar 48000 -ac 1 -c:a pcm_s16le "$out"
  rm -f "$dir"/part*.wav "$dir"/pause*.wav "$dir/line.txt"
}
say slt "$dir/ada.wav" "Good morning team. Let us talk about the new billing page." \
  "We decided to ship the billing page on Friday." "Ben, please write the release notes by Thursday."
say rms "$dir/ben.wav" "Sounds good to me. I will write the release notes by Thursday." \
  "Open question. Do we need a migration for the old invoices?" "I will check the invoices tomorrow."
