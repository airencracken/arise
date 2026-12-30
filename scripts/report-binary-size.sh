#!/usr/bin/env bash
# Advisory comparison against the last published Linux amd64 static executable.
binary=${1:-arise}
arch=${2:-}
baseline=28811424
bytes=$(stat -Lc %s -- "$binary") || exit 1
if [[ ! -f $binary || $bytes == 0 ]]; then
	printf 'Expected a nonempty regular binary at %s\n' "$binary" >&2
	exit 1
fi
printf 'Static binary (%s) %d bytes' "$arch" "$bytes"
if [[ $arch != linux/amd64 ]]; then
	printf '\n'
	exit 0
fi
delta=$((bytes - baseline))
printf ' (%+d bytes from 0.1.11)\n' "$delta"
if ((delta * 100 > baseline * 5)); then
	printf 'Warning: static binary grew by more than 5%%. Review the size change before release.\n' >&2
fi
