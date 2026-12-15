#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
source dev/service.sh
name=${1:?service name required}
require_service_name "$name"
profile=${2-http}
case "$profile" in
    http) ;;
    grpc|http-grpc|worker|http-postgres|grpc-postgres)
        [[ -d dev/profiles ]] || fail "This standalone project supports only the http profile."
        ;;
    *) fail "Use http, http-postgres, grpc, grpc-postgres, http-grpc or worker." ;;
esac
if [[ $profile == *-postgres ]]; then
    case $name in postgres|template0|template1) fail "Reserved database name: $name" ;; esac
    (( ${#name} <= 54 )) || fail "Database role name too long for $name."
fi
module=$(go list -m -f '{{.Path}}')
[[ $module =~ ^[A-Za-z0-9._~/-]+$ ]] || { echo "Unsupported module path" >&2; exit 2; }
dir="services/$name"
mkdir -p services
mkdir "$dir"
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/cmd/$name" "$dir/internal/app"
render() {
    sed -e "s|__SERVICE__|$name|g" -e "s|__MODULE__|$module|g" \
        -e "s|__APP__|app|g" "$1" >"$2"
}
render dev/http/main.go.tmpl "$dir/cmd/$name/main.go"
if [[ -d dev/profiles ]]; then
    bash dev/profiles/render.sh "$name" "$module" "$profile"
else
    render dev/http/run.go.tmpl "$dir/internal/app/run.go"
    cp dev/http/validate_test.go.tmpl "$dir/internal/app/validate_test.go"
    render dev/http/README.md "$dir/README.md"
    cp dev/http/smoke.sh "$dir/"
fi
gofmt -w "$dir"
trap - EXIT
echo "Created $dir. Run just check, just images and just smoke."
