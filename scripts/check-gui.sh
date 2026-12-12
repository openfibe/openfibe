#!/usr/bin/env bash
# Проверка модуля gui/ (add-gui, design §11). Гейт корня gui/ не видит: у него
# свой go.mod, Wails с cgo и фронтенд на TypeScript.
#
#   scripts/check-gui.sh
#
# Фронтенд: типы, vitest, сборка в frontend/dist (её встраивает main.go).
# Привязки frontend/bindings генерируются заново и обязаны совпасть с
# закоммиченными, уведомления о лицензиях — тоже. Go: vet, test, сборка приложения. Корень: собирается без cgo,
# и Wails в его go.mod не попал.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
# Объекты cgo — под ту же версию macOS, что у компоновщика Wails (иначе ld шумит).
if [ "$(uname)" = Darwin ]; then
	export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=13.0"
	export CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=13.0 -Wl,-no_warn_duplicate_libraries"
fi

cd "$root/gui/frontend"
npm ci --no-audit --no-fund --loglevel=error
npx tsc --noEmit
npx vitest run
npx vite build --logLevel warn

cd "$root/gui"
wails=$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3)
go run "github.com/wailsapp/wails/v3/cmd/wails3@$wails" generate bindings -ts -i -silent -d frontend/bindings ./...
if ! git diff --quiet -- frontend/bindings || [ -n "$(git ls-files --others --exclude-standard -- frontend/bindings)" ]; then
	git status --short -- frontend/bindings >&2
	echo "check-gui: frontend/bindings differ from the Go API: commit the regenerated bindings" >&2
	exit 1
fi
unformatted=$(gofmt -l $(go list -f "{{.Dir}}" ./...))
if [ -n "$unformatted" ]; then
	echo "check-gui: run gofmt on: $unformatted" >&2
	exit 1
fi
# Уведомления о лицензиях приложения пересобираются и обязаны совпасть с закоммиченными.
node "$root/scripts/third-party-notices-gui.mjs"
if ! git diff --quiet -- THIRD_PARTY_NOTICES.md third_party || [ -n "$(git ls-files --others --exclude-standard -- THIRD_PARTY_NOTICES.md third_party)" ]; then
	git status --short -- THIRD_PARTY_NOTICES.md third_party >&2
	echo "check-gui: gui/THIRD_PARTY_NOTICES.md or gui/third_party differ from the dependencies: commit the regenerated notices" >&2
	exit 1
fi
go vet ./...
go test -count=1 ./...
go build -o /dev/null .

cd "$root"
CGO_ENABLED=0 go build ./...
if grep -q wailsapp go.mod go.sum; then
	echo "check-gui: the root module must not depend on Wails" >&2
	exit 1
fi
echo "check-gui: ok"
