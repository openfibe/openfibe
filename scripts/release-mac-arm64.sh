#!/usr/bin/env bash
# Последний шаг выпуска на Mac с Apple silicon (add-gui, задача 7.1, решение 90).
# Раннеры macOS arm64 GitHub часами не дают машину, поэтому darwin/arm64 собирается
# и проверяется здесь. Workflow release создаёт черновик выпуска с остальными
# архивами; скрипт собирает приложение darwin/arm64 из тега, запускает его и архив
# fibe darwin/arm64 из черновика, выкладывает архив, дописывает его сумму
# в checksums.txt и только потом публикует выпуск.
#
#   scripts/release-mac-arm64.sh v1.2.3           выпуск
#   scripts/release-mac-arm64.sh --check <версия>  только сборка и проверка приложения, без GitHub;
#                                                  версия — тега или, без тега, текущего коммита
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)
repo=openfibe/openfibe

die() {
	echo "release-mac-arm64: $*" >&2
	exit 1
}

check=false
if [ "${1:-}" = --check ]; then
	check=true
	shift
fi
[ $# -eq 1 ] || die "usage: scripts/release-mac-arm64.sh [--check] <version>"
version=$1
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "version $version is not vX.Y.Z"
[ "$(uname -s)/$(uname -m)" = Darwin/arm64 ] || die "run it on a Mac with Apple silicon"

# Сборка — из отдельной рабочей копии: неотслеживаемые файлы основной сделали бы
# дерево изменённым, и build-app.sh отказал бы. При --check без тега — текущий коммит.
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
	git -C "$root" worktree remove --force "$work/src" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT

if ! $check; then
	draft=$(gh release view "$version" --repo "$repo" --json isDraft --jq .isDraft) ||
		die "release $version not found: wait until the release workflow creates the draft"
	[ "$draft" = true ] || die "release $version is already published"
fi

git -C "$root" worktree add --quiet --detach "$work/src" "$ref"
"$work/src/scripts/build-app.sh" "$version" "$work/dist"

# Те же проверки, что у задания smoke в release.yml.
name=fibe-app_${version#v}_darwin_arm64
mkdir "$work/x"
tar -xzf "$work/dist/$name.tar.gz" -C "$work/x"
app=$work/x/$name/OpenFibe.app
codesign --verify --strict "$app"
id=$(codesign -dv "$app" 2>&1 | sed -n 's/^Identifier=//p')
[ "$id" = dev.openfibe.app ] || die "bundle identifier is $id, expected dev.openfibe.app"
line=$("$app/Contents/MacOS/OpenFibe" --version)
echo "$line"
case "$line" in
"fibe-app $version darwin/arm64 "*) ;;
*) die "unexpected version line of the app" ;;
esac
if $check; then
	echo "release-mac-arm64: $name.tar.gz is built and checked, nothing uploaded"
	exit 0
fi

# Архив fibe darwin/arm64 собрал workflow, а запустить его можно только здесь.
cli=fibe_${version#v}_darwin_arm64
mkdir "$work/rel"
gh release download "$version" --repo "$repo" --dir "$work/rel" --pattern "$cli.tar.gz" --pattern checksums.txt
cd "$work/rel"
grep -q "  $cli.tar.gz\$" checksums.txt || die "checksums.txt has no sum for $cli.tar.gz"
shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf "$cli.tar.gz"
line=$("$cli/fibe" version)
echo "$line"
case "$line" in
"fibe $version darwin/arm64 "*) ;;
*) die "unexpected version line of fibe" ;;
esac
# Остальные архивы черновика собраны из того же коммита, что приложение.
built=$(go version -m "$cli/fibe" | awk '$1 == "build" && $2 ~ /^vcs.revision=/ { sub(/^vcs.revision=/, "", $2); print $2 }')
[ "$built" = "$commit" ] || die "the draft was built from ${built:-an unknown commit}, the tag is $commit"
# Файл должен быть: без него report не открывает базу и SQLite не проверяется.
: >"$work/journal.db"
FIBE_JOURNAL="$work/journal.db" "$cli/fibe" report >/dev/null

# Повторный запуск после обрыва: прежняя сумма приложения заменяется новой,
# архив перезаписывается --clobber.
grep -v "  $name.tar.gz\$" checksums.txt >checksums.new || true
(cd "$work/dist" && shasum -a 256 "$name.tar.gz") >>checksums.new
mv checksums.new checksums.txt
gh release upload "$version" --repo "$repo" --clobber "$work/dist/$name.tar.gz" checksums.txt
gh release edit "$version" --repo "$repo" --draft=false
echo "release-mac-arm64: $version is published"
