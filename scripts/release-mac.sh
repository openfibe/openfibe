#!/usr/bin/env bash
# Последний шаг выпуска на Mac с Apple silicon (release-mac-local; прежде — add-gui 7.1,
# решение 90). Раннеры macOS GitHub не дают машину вовремя, поэтому приложение обеих
# архитектур macOS собирается и проверяется здесь: darwin/amd64 — кросс-сборкой,
# запуск под Rosetta 2. Workflow release создаёт черновик с архивами fibe всех
# платформ и приложением Linux; скрипт собирает оба приложения macOS из тега,
# запускает их и архивы fibe macOS из черновика, выкладывает приложения, дописывает
# их суммы в checksums.txt и только потом публикует выпуск.
#
#   scripts/release-mac.sh v1.2.3           выпуск
#   scripts/release-mac.sh --check <версия>  только сборка и проверка приложений, без GitHub;
#                                            версия — тега или, без тега, текущего коммита
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)
repo=openfibe/openfibe
archs=(arm64 amd64)

die() {
	echo "release-mac: $*" >&2
	exit 1
}

# Имя архитектуры для lipo и arch: у Go amd64, у Apple x86_64.
machine() {
	case "$1" in
	amd64) echo x86_64 ;;
	*) echo "$1" ;;
	esac
}

check=false
if [ "${1:-}" = --check ]; then
	check=true
	shift
fi
[ $# -eq 1 ] || die "usage: scripts/release-mac.sh [--check] <version>"
version=$1
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "version $version is not vX.Y.Z"
[ "$(uname -s)/$(uname -m)" = Darwin/arm64 ] || die "run it on a Mac with Apple silicon"
# До сборки и выкладки: без Rosetta 2 darwin/amd64 не запустить.
arch -x86_64 /usr/bin/true 2>/dev/null ||
	die "Rosetta 2 is not installed: run softwareupdate --install-rosetta --agree-to-license"

# Сборка — из отдельных рабочих копий: неотслеживаемые файлы основной сделали бы
# дерево изменённым, и build-app.sh отказал бы; vite build меняет дерево, поэтому
# у каждой архитектуры своя копия. При --check без тега — текущий коммит.
ref=$version
if ! git rev-parse -q --verify "refs/tags/$version" >/dev/null; then
	$check || die "tag $version not found: run git fetch --tags"
	ref=HEAD
fi
commit=$(git rev-parse "$ref^{commit}")
if ! $check; then
	# Тег могли перевыпустить с другой машины: fetch без --force локальный не обновит.
	remote=$(git ls-remote origin "refs/tags/$version^{}" | cut -f1)
	[ "$remote" = "$commit" ] ||
		die "local tag $version is $commit, on GitHub it is ${remote:-missing}: run git fetch --force origin tag $version"
fi
work=$(mktemp -d)
cleanup() {
	for a in "${archs[@]}"; do
		git -C "$root" worktree remove --force "$work/src-$a" 2>/dev/null || true
	done
	rm -rf "$work"
}
trap cleanup EXIT

if ! $check; then
	draft=$(gh release view "$version" --repo "$repo" --json isDraft --jq .isDraft) ||
		die "release $version not found: wait until the release workflow creates the draft"
	[ "$draft" = true ] || die "release $version is already published"
fi

mkdir "$work/dist"
for a in "${archs[@]}"; do
	git -C "$root" worktree add --quiet --detach "$work/src-$a" "$ref"
	GOARCH=$a "$work/src-$a/scripts/build-app.sh" "$version" "$work/dist-$a"
	mv "$work/dist-$a"/*.tar.gz "$work/dist/"
done

# Те же проверки, что были у задания smoke в release.yml, и архитектура бандла.
for a in "${archs[@]}"; do
	name=fibe-app_${version#v}_darwin_$a
	mkdir "$work/x-$a"
	tar -xzf "$work/dist/$name.tar.gz" -C "$work/x-$a"
	app=$work/x-$a/$name/OpenFibe.app
	bin=$app/Contents/MacOS/OpenFibe
	codesign --verify --strict "$app"
	# sed дочитывает вывод: grep -q закрыл бы канал раньше, и codesign упал бы по SIGPIPE.
	id=$(codesign -dv "$app" 2>&1 | sed -n 's/^Identifier=//p')
	[ "$id" = dev.openfibe.app ] || die "bundle identifier of $name is $id, expected dev.openfibe.app"
	has=$(lipo -archs "$bin")
	[ "$has" = "$(machine "$a")" ] || die "$name holds architectures \"$has\", expected $(machine "$a")"
	minos=$(vtool -show-build "$bin" | awk '$1 == "minos" { print $2 }')
	[ "$minos" = 13.0 ] || die "$name needs macOS ${minos:-unknown}, expected 13.0"
	line=$(arch "-$(machine "$a")" "$bin" --version)
	echo "$line"
	case "$line" in
	"fibe-app $version darwin/$a "*) ;;
	*) die "unexpected version line of $name" ;;
	esac
done
if $check; then
	echo "release-mac: the macOS app archives are built and checked, nothing uploaded"
	exit 0
fi

# Архивы fibe macOS собрал workflow, а запускает их этот Mac.
mkdir "$work/rel"
patterns=(--pattern checksums.txt)
for a in "${archs[@]}"; do
	patterns+=(--pattern "fibe_${version#v}_darwin_$a.tar.gz")
done
gh release download "$version" --repo "$repo" --dir "$work/rel" "${patterns[@]}"
cd "$work/rel"
for a in "${archs[@]}"; do
	cli=fibe_${version#v}_darwin_$a
	[ -f "$cli.tar.gz" ] || die "the draft has no $cli.tar.gz"
	grep -q "  $cli.tar.gz\$" checksums.txt || die "checksums.txt has no sum for $cli.tar.gz"
done
shasum -a 256 --ignore-missing -c checksums.txt
for a in "${archs[@]}"; do
	cli=fibe_${version#v}_darwin_$a
	tar -xzf "$cli.tar.gz"
	line=$(arch "-$(machine "$a")" "$cli/fibe" version)
	echo "$line"
	case "$line" in
	"fibe $version darwin/$a "*) ;;
	*) die "unexpected version line of $cli" ;;
	esac
	# Архивы черновика собраны из того же коммита, что приложения.
	built=$(go version -m "$cli/fibe" | awk '$1 == "build" && $2 ~ /^vcs.revision=/ { sub(/^vcs.revision=/, "", $2); print $2 }')
	[ "$built" = "$commit" ] || die "$cli in the draft was built from ${built:-an unknown commit}, the tag is $commit"
	# Файл должен быть: без него report не открывает базу и SQLite не проверяется.
	: >"$work/journal-$a.db"
	FIBE_JOURNAL="$work/journal-$a.db" arch "-$(machine "$a")" "$cli/fibe" report >/dev/null
done

# Повторный запуск после обрыва: прежние суммы приложений заменяются новыми,
# архивы перезаписываются --clobber.
cp checksums.txt checksums.new
apps=()
for a in "${archs[@]}"; do
	name=fibe-app_${version#v}_darwin_$a
	grep -v "  $name.tar.gz\$" checksums.new >checksums.tmp || true
	mv checksums.tmp checksums.new
	(cd "$work/dist" && shasum -a 256 "$name.tar.gz") >>checksums.new
	apps+=("$work/dist/$name.tar.gz")
done
mv checksums.new checksums.txt
# Сборки идут минуты: за это время выпуск могли опубликовать — тогда не трогать его.
draft=$(gh release view "$version" --repo "$repo" --json isDraft --jq .isDraft)
[ "$draft" = true ] || die "release $version was published while this script ran: nothing uploaded"
gh release upload "$version" --repo "$repo" --clobber "${apps[@]}" checksums.txt
gh release edit "$version" --repo "$repo" --draft=false
echo "release-mac: $version is published"
