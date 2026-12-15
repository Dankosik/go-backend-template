#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
source dev/service.sh
name=${1:?service name required}
require_service_name "$name"
module=$(go list -m -f '{{.Path}}')
[[ $module =~ ^[A-Za-z0-9._~/-]+$ ]] || { echo "Unsupported module path" >&2; exit 2; }
dir="services/$name"
mkdir -p services
mkdir "$dir"
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/cmd/$name" "$dir/internal/app"
render() {
    sed -e "s|__SERVICE__|$name|g" -e "s|__MODULE__|$module|g" "$1" >"$2"
}
render dev/http/main.go.tmpl "$dir/cmd/$name/main.go"
render dev/http/run.go.tmpl "$dir/internal/app/run.go"
cp dev/http/validate_test.go.tmpl "$dir/internal/app/validate_test.go"
render dev/http/README.md "$dir/README.md"
cp dev/http/smoke.sh "$dir/"
gofmt -w "$dir"
trap - EXIT
echo "Created $dir. Run just check, just images and just smoke."
