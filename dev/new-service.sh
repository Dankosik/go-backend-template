#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
source dev/service.sh
name=${1:?service name required}
require_service_name "$name"
shift
profile=http
if [[ $# -gt 0 && $1 != --* ]]; then profile=$1; shift; fi
case "$profile" in
    http|grpc|http-grpc|worker) ;;
    http-postgres|grpc-postgres) profile=${profile%-postgres}; set -- --postgres "$@" ;;
    *) fail "Use http, http-postgres, grpc, grpc-postgres, http-grpc or worker." ;;
esac
if [[ ! -d dev/profiles && ( $profile != http || $# -gt 0 ) ]]; then
    fail "This standalone project supports only the http profile."
fi
database=false
http_client=false
peers=""
for option in "$@"; do
    case $option in
        --postgres) [[ $database == false ]] || fail "Duplicate --postgres"; database=true ;;
        --http-client) [[ $http_client == false ]] || fail "Duplicate --http-client"; http_client=true ;;
        --grpc-client=*)
            peer=${option#*=}
            require_service_name "$peer"
            case $peer in request|rpc|startup|shutdown) fail "Reserved timeout prefix: $peer" ;; esac
            [[ $peer != "$name" ]] || fail "Choose a different peer."
            [[ " $peers " != *" $peer "* ]] || fail "Duplicate gRPC peer: $peer"
            [[ $profile != http-grpc || $peer != validation ]] || fail "The gateway already owns the validation client."
            peers="${peers:+$peers }$peer" ;;
        *) fail "Unknown component: $option" ;;
    esac
done
if [[ $database == true ]]; then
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
    printf '%s\n' "$profile" "$@" > "$dir/service.profile"
    bash dev/profiles/render.sh "$name" "$module" "$profile" "$database" "$http_client" "$peers"
else
    render dev/http/run.go.tmpl "$dir/internal/app/run.go"
    cp dev/http/validate_test.go.tmpl "$dir/internal/app/validate_test.go"
    render dev/http/README.md "$dir/README.md"
    render dev/http/smoke.sh "$dir/smoke.sh"
fi
gofmt -w "$dir"
trap - EXIT
echo "Created $dir. Run just check, just images and just smoke."
