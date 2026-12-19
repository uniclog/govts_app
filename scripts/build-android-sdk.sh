#!/usr/bin/env bash
# Builds android-sdk.zip: sonoryx.aar with RNNoise, the Java sources jar, the
# developer guide and the third-party notices.
#
# github.com/MarcosTypeAP/go-rnnoise ships librnnoise.a for x86 Linux and
# Windows only, and Android counts as linux for cgo, so the ARM link fails.
# This script builds RNNoise from the xiph release for every Android ABI,
# points a copy of go-rnnoise at those libraries through a Go workspace and
# runs gomobile bind. The repository (go.mod, go.sum, sources) stays unchanged.
#
# Needs: Go, a JDK (17+), ANDROID_HOME with an NDK (ANDROID_NDK_HOME or the
# newest one under $ANDROID_HOME/ndk), curl, tar, perl. Runs on Linux, macOS
# and Git Bash on Windows.
#
# Usage: scripts/build-android-sdk.sh [output.zip]
#   default output: bin/android-sdk.zip
#   WORK_DIR  build folder (default: bin/android-sdk-build; must not be an
#             ancestor of the system temp folder)
#   REPO_DIR  checkout to build (default: the one this script lives in), e.g.
#             an older release tag checked out elsewhere

set -euo pipefail

RNNOISE_VERSION=0.2
RNNOISE_SHA256=90fce4b00b9ff24c08dbfe31b82ffd43bae383d85c5535676d28b0a2b11c0d37
RNNOISE_URL="https://github.com/xiph/rnnoise/releases/download/v${RNNOISE_VERSION}/rnnoise-${RNNOISE_VERSION}.tar.gz"
GOMOBILE_VERSION=v0.0.0-20261210021432-8278c22f72ca
API_LEVEL=26
# ABI name, clang target triple, GOARCH
ABIS=(
  "arm64-v8a aarch64-linux-android arm64"
  "armeabi-v7a armv7a-linux-androideabi arm"
  "x86 i686-linux-android 386"
  "x86_64 x86_64-linux-android amd64"
)

log() { printf '==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# Native tools on Windows want D:/x paths, not /d/x.
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) host_tag=windows-x86_64; exe=.exe; native() { cygpath -m "$1"; } ;;
  Darwin) host_tag=darwin-x86_64; exe=; native() { printf '%s' "$1"; } ;;
  *) host_tag=linux-x86_64; exe=; native() { printf '%s' "$1"; } ;;
esac

repo=$(native "$(cd "${REPO_DIR:-$(dirname "$0")/..}" && pwd)")
[ -f "$repo/go.mod" ] || die "not a Go module: $repo"
out=${1:-$repo/bin/android-sdk.zip}
work=${WORK_DIR:-$repo/bin/android-sdk-build}
mkdir -p "$work" "$(dirname "$out")"
work=$(native "$(cd "$work" && pwd)")
out=$(native "$(cd "$(dirname "$out")" && pwd)")/$(basename "$out")

# --- toolchain ---------------------------------------------------------------
log Toolchain
: "${ANDROID_HOME:=${ANDROID_SDK_ROOT:-}}"
[ -n "$ANDROID_HOME" ] || die 'ANDROID_HOME is not set'
ANDROID_HOME=$(native "$ANDROID_HOME")
if [ -z "${ANDROID_NDK_HOME:-}" ] || [ ! -d "$ANDROID_NDK_HOME" ]; then
  ndk_ver=$(ls "$ANDROID_HOME/ndk" 2>/dev/null | sort -V | tail -1 || true)
  [ -n "$ndk_ver" ] || die "no NDK in $ANDROID_HOME/ndk"
  ANDROID_NDK_HOME=$ANDROID_HOME/ndk/$ndk_ver
fi
ANDROID_NDK_HOME=$(native "$ANDROID_NDK_HOME")
export ANDROID_HOME ANDROID_NDK_HOME
llvm=$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/$host_tag/bin
clang=$llvm/clang$exe
ar=$llvm/llvm-ar$exe
[ -x "$clang" ] || die "clang not found: $clang"
command -v jar >/dev/null || die 'jar (JDK) not found in PATH'
echo "SDK $ANDROID_HOME"
echo "NDK $ANDROID_NDK_HOME"
echo "Go  $(go env GOVERSION)"

gobin=$(go env GOBIN)
[ -n "$gobin" ] || gobin=$(go env GOPATH)/bin
export PATH="$(cd "$gobin" 2>/dev/null && pwd || echo "$gobin"):$PATH"

# --- RNNoise -----------------------------------------------------------------
log "RNNoise $RNNOISE_VERSION"
tarball=$work/rnnoise-$RNNOISE_VERSION.tar.gz
src=$work/rnnoise-$RNNOISE_VERSION
if [ ! -f "$tarball" ]; then
  curl -fsSL --retry 3 -o "$tarball.part" "$RNNOISE_URL"
  mv "$tarball.part" "$tarball"
fi
echo "$RNNOISE_SHA256  $tarball" | sha256sum -c - >/dev/null || die "checksum mismatch: $tarball"
[ -f "$src/src/rnnoise_data.c" ] || tar --force-local -xzf "$tarball" -C "$work"

# The 0.2 tarball misses src/os_support.h, which the non-x86 paths of vec.h
# include (x86 builds take vec_avx.h and never need it). Provide the one macro
# they use, defined like RNN_CLEAR in common.h.
shim=$work/shim
mkdir -p "$shim"
cat >"$shim/os_support.h" <<'EOF'
/* Stand-in for os_support.h, missing from the RNNoise 0.2 release tarball. */
#ifndef OS_SUPPORT_H
#define OS_SUPPORT_H
#include "common.h"
#ifndef OPUS_CLEAR
#define OPUS_CLEAR(dst, n) RNN_CLEAR(dst, n)
#endif
#endif
EOF

sources=(denoise rnn pitch kiss_fft celt_lpc nnet nnet_default parse_lpcnet_weights rnnoise_data rnnoise_tables)
cflags=(-O3 -fPIC -ffunction-sections -fdata-sections -fvisibility=hidden
  -DRNNOISE_BUILD -DDISABLE_DEBUG_FLOAT -DNDEBUG -Wno-#warnings
  "-I$src/include" "-I$src/src" "-I$shim")

for entry in "${ABIS[@]}"; do
  read -r abi triple _ <<<"$entry"
  obj=$work/obj/$abi
  [ -f "$obj/librnnoise.a" ] && continue
  log "Compile RNNoise for $abi"
  mkdir -p "$obj"
  objs=()
  for name in "${sources[@]}"; do
    "$clang" "--target=$triple$API_LEVEL" "${cflags[@]}" -c "$src/src/$name.c" -o "$obj/$name.o"
    objs+=("$obj/$name.o")
  done
  "$ar" rcs "$obj/librnnoise.a" "${objs[@]}"
done

# --- go-rnnoise copy with Android cgo flags ----------------------------------
log 'go-rnnoise copy'
upstream_dir=$(cd "$repo" && GOWORK=off go list -m -f '{{.Dir}}' github.com/MarcosTypeAP/go-rnnoise)
upstream_ver=$(cd "$repo" && GOWORK=off go list -m -f '{{.Version}}' github.com/MarcosTypeAP/go-rnnoise)
[ -n "$upstream_dir" ] || die 'go-rnnoise is not in the module cache (go mod download)'
patched=$work/go-rnnoise
rm -rf "$patched"
cp -R "$(native "$upstream_dir")" "$patched"
chmod -R u+w "$patched"
perl -0pi -e '
  s{// #cgo linux CFLAGS: ([^\r\n]*)\r?\n// #cgo linux LDFLAGS: ([^\r\n]*)}{// #cgo linux,!android CFLAGS: $1
// #cgo linux,!android LDFLAGS: $2
//
// #cgo android CFLAGS: -I\${SRCDIR}/rnnoise/android/include
// #cgo android,arm64 LDFLAGS: -L\${SRCDIR}/rnnoise/android/arm64-v8a -lrnnoise -lm
// #cgo android,arm LDFLAGS: -L\${SRCDIR}/rnnoise/android/armeabi-v7a -lrnnoise -lm
// #cgo android,386 LDFLAGS: -L\${SRCDIR}/rnnoise/android/x86 -lrnnoise -lm
// #cgo android,amd64 LDFLAGS: -L\${SRCDIR}/rnnoise/android/x86_64 -lrnnoise -lm} or die "cgo linux flags not found\n"
' "$patched/rnnoise.go"
mkdir -p "$patched/rnnoise/android/include"
cp "$src/include/rnnoise.h" "$patched/rnnoise/android/include/"
for entry in "${ABIS[@]}"; do
  read -r abi _ _ <<<"$entry"
  mkdir -p "$patched/rnnoise/android/$abi"
  cp "$work/obj/$abi/librnnoise.a" "$patched/rnnoise/android/$abi/"
done

# --- DenoiseState size check -------------------------------------------------
# go-rnnoise mirrors the C struct in Go and panics at start-up when the sizes
# differ, so compare them for every ABI before building.
log 'DenoiseState size check'
check=$work/sizecheck
mkdir -p "$check/gosize"
{
  printf 'package main\n\nimport (\n\t"fmt"\n\t"unsafe"\n)\n\n'
  awk '/^const FrameSize/{on=1} /^\/\/ RNNModel holds/{on=0} on' "$patched/rnnoise.go"
  printf '\nfunc main() { fmt.Print(unsafe.Sizeof(DenoiseState{})) }\n'
} >"$check/gosize/main.go"
grep -q 'type DenoiseState struct' "$check/gosize/main.go" || die 'DenoiseState not found in go-rnnoise'
printf 'module gosize\n\ngo 1.21\n' >"$check/gosize/go.mod"
host_goos=$(go env GOHOSTOS)
go_size_64=$(cd "$check/gosize" && GOWORK=off CGO_ENABLED=0 GOOS=$host_goos GOARCH=amd64 go run .)
go_size_32=$(cd "$check/gosize" && GOWORK=off CGO_ENABLED=0 GOOS=$host_goos GOARCH=386 go run .)
printf '#include "denoise.c"\nconst int sonoryx_state_size = sizeof(DenoiseState);\n' >"$check/csize.c"
for entry in "${ABIS[@]}"; do
  read -r abi triple goarch <<<"$entry"
  "$clang" "--target=$triple$API_LEVEL" "${cflags[@]}" -S "$check/csize.c" -o "$check/$abi.s"
  c_size=$(awk '/^sonoryx_state_size:/{f=1;next} f&&/^[ \t]*\.(long|word)[ \t]+[0-9]+/{print $2; exit}' "$check/$abi.s")
  case $goarch in arm64|amd64) go_size=$go_size_64 ;; *) go_size=$go_size_32 ;; esac
  printf '%-12s C=%s Go=%s\n' "$abi" "$c_size" "$go_size"
  [ -n "$c_size" ] && [ "$c_size" = "$go_size" ] || die "DenoiseState size mismatch for $abi"
done

# --- workspace ---------------------------------------------------------------
log 'Go workspace'
go_version=$(awk '$1=="go"{print $2; exit}' "$repo/go.mod")
module_path=$(awk '$1=="module"{print $2; exit}' "$repo/go.mod")
deps=$work/mobiledeps
mkdir -p "$deps"
printf 'module sonoryx.local/mobiledeps\n\ngo %s\n' "$go_version" >"$deps/go.mod"
printf '// Package mobiledeps keeps golang.org/x/mobile in the workspace build list for gomobile bind.\npackage mobiledeps\n\nimport _ "golang.org/x/mobile/bind"\n' >"$deps/deps.go"
(cd "$deps" && GOWORK=off go get "golang.org/x/mobile/bind@$GOMOBILE_VERSION" && GOWORK=off go mod tidy)
rm -f "$work/go.work.sum"
cat >"$work/go.work" <<EOF
go $go_version

use (
	$repo
	./mobiledeps
)

replace github.com/MarcosTypeAP/go-rnnoise $upstream_ver => ./go-rnnoise
EOF

# --- gomobile bind -----------------------------------------------------------
log 'gomobile bind'
GOWORK=off go install "golang.org/x/mobile/cmd/gomobile@$GOMOBILE_VERSION" "golang.org/x/mobile/cmd/gobind@$GOMOBILE_VERSION"
# gomobile reads the module graph with 'go list -m all' in the current folder,
# then builds in a temporary module of its own that must not see go.work. So
# GOWORK stays unset: go finds go.work in this folder, the temp folder has none.
pkg=$work/package
rm -rf "$pkg"
mkdir -p "$pkg/LICENSES"
(cd "$work" && unset GOWORK && gomobile bind -target=android -androidapi=$API_LEVEL -javapkg=io.uniclog \
  -trimpath -ldflags='-w -s' -o "$pkg/sonoryx.aar" "$module_path/sdk/mobile")

# --- package -----------------------------------------------------------------
log 'Package'
cp "$repo/docs/android-sdk.md" "$pkg/README.md"
cp "$repo/LICENSE" "$pkg/LICENSES/LICENSE"
cp "$repo/THIRD_PARTY_NOTICES.md" "$pkg/LICENSES/THIRD_PARTY_NOTICES.md"
cp "$src/COPYING" "$pkg/LICENSES/RNNOISE_COPYING"
rm -f "$out"
jar --create --no-manifest --file "$out" -C "$pkg" .
log "Done: $out"
ls -l "$out"
