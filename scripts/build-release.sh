#!/usr/bin/env bash
# Собирает архивы выпуска и checksums.txt. Запускать на чистом дереве тега.
#
#   scripts/build-release.sh v1.2.3 dist
set -euo pipefail
cd "$(dirname "$0")/.."

targets="darwin/amd64 darwin/arm64 linux/amd64 linux/arm64"

die() {
	echo "build-release: $*" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: scripts/build-release.sh <version> <output directory>"
version=$1
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "version $version is not vX.Y.Z"
mkdir -p "$2"
out=$(cd "$2" && pwd)
# Старый архив не должен попасть в выпуск.
[ -z "$(ls -A "$out")" ] || die "output directory $out is not empty"

# Архивы складываются в $work и переносятся в конце: сбой не оставит половину выпуска,
# а каталог назначения внутри дерева не сделает его изменённым.
work=$(mktemp -d)
mkdir "$work/archives"
trap 'rm -rf "$work"' EXIT

for target in $targets; do
	os=${target%/*}
	arch=${target#*/}
	name=fibe_${version#v}_${os}_${arch}
	dir=$work/$name
	mkdir -p "$dir/third_party"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$dir/fibe" ./cmd/fibe
	# Версию вписывает сам go: другой коммит или изменённое дерево дадут другую.
	built=$(go version -m "$dir/fibe" | awk '$1 == "mod" { print $3 }')
	[ "$built" = "$version" ] || die "the binary reports version $built, expected $version: build from a clean checkout of the tag"
	cp README.md LICENSE NOTICE THIRD_PARTY_NOTICES.md "$dir/"
	cp -R third_party/licenses "$dir/third_party/"
	cp -R examples "$dir/"
	# COPYFILE_DISABLE: tar на macOS не кладёт в архив файлы «._*».
	COPYFILE_DISABLE=1 tar --owner=0 --group=0 -C "$work" -czf "$work/archives/$name.tar.gz" "$name"
done

cd "$work/archives"
if command -v sha256sum >/dev/null; then
	sha256sum fibe_*.tar.gz >checksums.txt
else
	shasum -a 256 fibe_*.tar.gz >checksums.txt
fi
mv ./* "$out/"
ls "$out"
