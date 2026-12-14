#!/usr/bin/env bash
# Собирает архив настольного приложения для платформы этой машины (add-gui, задача 7.1).
# Окно собирается с cgo, поэтому Linux собирается на машине своей платформы. На Mac
# с Apple silicon GOARCH=amd64 даёт архив darwin/amd64 (release-mac-local): clang
# из Xcode собирает x86_64, проверка версии идёт под Rosetta 2.
# Запускать на чистом дереве тега; нужны Go, Node.js с npm и, на Linux,
# пакеты разработки GTK 4 и WebKitGTK 6.0.
#
#   scripts/build-app.sh v1.2.3 dist
#   GOARCH=amd64 scripts/build-app.sh v1.2.3 dist   (Mac с Apple silicon)
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)

die() {
	echo "build-app: $*" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: scripts/build-app.sh <version> <output directory>"
version=$1
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "version $version is not vX.Y.Z"
os=$(go env GOOS)
arch=$(go env GOARCH)
case "$os" in
darwin | linux) ;;
*) die "the app is built on macOS and Linux only, not on $os" ;;
esac
mkdir -p "$2"
out=$(cd "$2" && pwd)
[ -z "$(ls -A "$out")" ] || die "output directory $out is not empty"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Дерево сверяется с версией до сборки фронтенда: vite build меняет frontend/dist.
# Версию коммита назначает go так же, как в scripts/build-release.sh.
CGO_ENABLED=0 go build -o "$work/fibe" ./cmd/fibe
built=$(go version -m "$work/fibe" | awk '$1 == "mod" { print $3 }')
[ "$built" = "$version" ] || die "the tree is at version $built, expected $version: build from a clean checkout of the tag"

cd "$root/gui/frontend"
npm ci --no-audit --no-fund --loglevel=error
npx vite build --logLevel warn

cd "$root/gui"
if [ "$os" = darwin ]; then
	# Объекты cgo — под ту же версию macOS, что у компоновщика Wails; она же в Info.plist.
	export CGO_CFLAGS="-O2 -mmacosx-version-min=13.0"
	export CGO_LDFLAGS="-O2 -mmacosx-version-min=13.0 -Wl,-no_warn_duplicate_libraries"
fi
# production — сборка выпуска Wails: без инструментов разработчика, отладочного
# журнала и подмены фронтенда через FRONTEND_DEVSERVER_URL.
CGO_ENABLED=1 go build -tags production -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/fibe-app" .
line=$("$work/fibe-app" --version)
case "$line" in
"fibe-app $version $os/$arch "*) ;;
*) die "the app reports \"$line\", expected version $version for $os/$arch" ;;
esac

name=fibe-app_${version#v}_${os}_${arch}
dir=$work/$name
mkdir -p "$dir/third_party"
if [ "$os" = darwin ]; then
	app=$dir/OpenFibe.app
	mkdir -p "$app/Contents/MacOS"
	mv "$work/fibe-app" "$app/Contents/MacOS/OpenFibe"
	# Короткая версия бандла — только числа: X.Y.Z без суффикса.
	short=${version#v}
	short=${short%%-*}
	cat >"$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleDisplayName</key>
	<string>OpenFibe</string>
	<key>CFBundleExecutable</key>
	<string>OpenFibe</string>
	<key>CFBundleIdentifier</key>
	<string>dev.openfibe.app</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>OpenFibe</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>$short</string>
	<key>CFBundleVersion</key>
	<string>$short</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>NSHighResolutionCapable</key>
	<true/>
</dict>
</plist>
EOF
	plutil -lint "$app/Contents/Info.plist" >/dev/null
	# Подпись ad-hoc: без нотаризации, но бандл цел, и уведомления macOS работают.
	codesign --force --sign - "$app"
	codesign --verify --strict "$app"
else
	mv "$work/fibe-app" "$dir/fibe-app"
fi
cp "$root/README.md" "$root/LICENSE" "$root/NOTICE" "$dir/"
cp "$root/gui/THIRD_PARTY_NOTICES.md" "$dir/"
cp -R "$root/gui/third_party/licenses" "$dir/third_party/"
# COPYFILE_DISABLE: tar на macOS не кладёт в архив файлы «._*».
COPYFILE_DISABLE=1 tar --owner=0 --group=0 -C "$work" -czf "$out/$name.tar.gz" "$name"
ls "$out"
