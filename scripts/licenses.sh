#!/bin/sh
# Writes the licenses of everything that is part of the released binaries to the
# given file. Most of them require that this text comes with the binaries.
set -eu

out=$1
mkdir -p "$(dirname "$out")"

# add NAME FILE...
add() {
	name=$1
	shift
	for file in "$@"; do
		printf '=== %s: %s ===\n\n' "$name" "$(basename "$file")"
		cat "$file"
		printf '\n\n'
	done
}

# Which modules are needed depends on the platform.
modules=$(
	for os in linux darwin windows; do
		for arch in amd64 arm64; do
			CGO_ENABLED=0 GOOS=$os GOARCH=$arch go list -deps \
				-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/phone
		done
	done | sort -u
)

{
	add "Go" "$(go env GOROOT)/LICENSE"
	add "Pico CSS" internal/web/static/vendor/pico/LICENSE.md
	echo "$modules" | while read -r path version dir; do
		[ -n "$path" ] || continue
		# A module without a license file makes this fail, as it should.
		add "$path $version" "$dir"/LICENSE*
	done
} >"$out"
