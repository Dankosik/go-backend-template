#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
module=${1:?module path required}
name=${2:?service name required}
destination=${3:?destination required}
[[ $module =~ ^[A-Za-z0-9][A-Za-z0-9._~/-]*$ ]] || { echo "Invalid module path" >&2; exit 2; }
[[ ! -e $destination && ! -L $destination ]] || { echo "Destination already exists" >&2; exit 2; }
[[ $destination == /* ]] || destination="$PWD/$destination"
revision=$(git rev-parse HEAD)
changes=$(git status --porcelain --untracked-files=all)
if [[ -n $changes ]]; then revision+=-dirty; fi
tmp=$(mktemp -d)
publishing=false
cleanup() {
    if [[ $publishing == true ]]; then rm -rf "$destination"; fi
    rm -rf "$tmp"
}
trap cleanup EXIT
mkdir -p "$tmp"/{.github/workflows,build,dev/http,docs,internal/platform/server}
cp .dockerignore .gitignore AGENTS.md LICENSE go.mod go.sum "$tmp/"
cp build/Dockerfile "$tmp/build/"
cp docs/runtime.md "$tmp/docs/"
cp dev/starter/{README.md,justfile} "$tmp/"
cp dev/{common.just,service.sh,new-service.sh,smoke.sh,evidence.sh} "$tmp/dev/"
cp dev/http/{main.go.tmpl,run.go.tmpl,validate_test.go.tmpl,README.md,smoke.sh} "$tmp/dev/http/"
mkdir "$tmp/internal/platform/logging"
cp .github/workflows/ci.yml "$tmp/.github/workflows/"
yq 'del(.updates[] | select(.package-ecosystem == "docker-compose"))' .github/dependabot.yml >"$tmp/.github/dependabot.yml"
source_module=$(go list -m -f '{{.Path}}')
export source_module module
yq '.linters.settings.depguard.rules.business.files |= map(select(contains("/domain/") or startswith("!"))) |
    del(.linters.settings.depguard.rules.transports.deny[] | select(.pkg | startswith(strenv(source_module) + "/services/"))) |
    (.linters.settings.depguard.rules[].deny[].pkg | select(. == strenv(source_module) + "/" or startswith(strenv(source_module) + "/"))) |= (strenv(module) + .[strenv(source_module) | length:])' .golangci.yml >"$tmp/.golangci.yml"
for file in internal/platform/{logging/{logger,logger_test},server/{config,config_test,listeners,listeners_test,drain_test,guard,guard_test}}.go; do
    sed "s|\"$source_module/|\"$module/|g" "$file" >"$tmp/$file"
done
printf '%s\n' "$revision" >"$tmp/TEMPLATE_REVISION"
(
    cd "$tmp"
    go mod edit -module="$module" -droptool=google.golang.org/grpc/cmd/protoc-gen-go-grpc -droptool=google.golang.org/protobuf/cmd/protoc-gen-go
    bash dev/new-service.sh "$name"
    go mod tidy
)
yq -p=toml -o=toml 'del(.tools.buf,.tools."aqua:pressly/goose",.tools.yq)' mise.toml >"$tmp/mise.toml"
mkdir -- "$destination"
publishing=true
cp -R "$tmp/." "$destination/"
publishing=false
echo "Created $destination from $revision. Review the files before initializing Git."
