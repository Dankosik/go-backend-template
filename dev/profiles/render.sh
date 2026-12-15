#!/usr/bin/env bash
set -euo pipefail
name=${1:?service required}
module=${2:?module required}
profile=${3:?profile required}
dir="services/$name"

render() {
    local command=$name
    if [[ ${3:-app} == rpcapp ]]; then command="$name-rpc"; fi
    sed -e "s|__SERVICE__|$name|g" -e "s|__MODULE__|$module|g" \
        -e "s|__APP__|${3:-app}|g" -e "s|__PROFILE__|$profile|g" -e "s|__COMMAND__|$command|g" \
        -e "s|__BLOCKED_CODE__|$blocked_code|g" -e "s|__RUN__|$instructions|g" \
        -e "s|__TEST__|$test_command|g" "$1" >"$2"
}

install_source() {
    mkdir -p "$dir/internal/$1"
    render "dev/profiles/$2.go.tmpl" "$dir/internal/$1/$2.go" "$1"
}

blocked_code=codes.OK
test_command="just test $name"
instructions="Run \"just run $name\"."
case "$profile" in
    *-postgres) instructions="Run \"just up\", \"just migrate $name\" and \"just run $name\". The local rule table rejects Blocked." ;;
    http-grpc) instructions="Run \"just run $name $name-rpc\" and \"just run $name\" in separate terminals. Override VALIDATION_TARGET to point at another validation server." ;;
    worker)
        test_command="go test -count=1 -tags integration ./services/$name/..."
        instructions="Set POLL_URL to a trusted HTTP endpoint and run \"just run $name\". The worker checks it once per second." ;;
esac
render dev/profiles/README.md "$dir/README.md"
if [[ $profile == worker ]]; then
    install_source app worker
    install_source app worker_integration_test
    render dev/profiles/worker.sh "$dir/smoke.sh"
    exit 0
fi

install_source domain validation
install_source domain validation_test
if [[ $profile == *-postgres ]]; then
    blocked_code=codes.InvalidArgument
    mkdir "$dir/migrations"
    render dev/profiles/rules.sql "$dir/migrations/00001_rules.sql"
    cp dev/profiles/verify.sql "$dir/"
    install_source postgres repository
    install_source app database
fi

if [[ $profile == http* ]]; then
    install_source httpapi handler
    install_source httpapi handler_test
    install_source app http
    render dev/profiles/http.sh "$dir/smoke.sh"
fi

rpc_app=app
rpc_smoke="$dir/smoke.sh"
if [[ $profile == http-grpc ]]; then
    rpc_app=rpcapp
    mkdir "$dir/cmd/$name-rpc"
    render dev/http/main.go.tmpl "$dir/cmd/$name-rpc/main.go" rpcapp
    rpc_smoke="$dir/cmd/$name-rpc/smoke.sh"
    install_source app remote
fi
if [[ $profile == *grpc* ]]; then
    install_source grpcserver server
    install_source grpcserver server_test
    install_source grpcserver smoke_test
    install_source "$rpc_app" grpc
    render dev/profiles/grpc.sh "$rpc_smoke"
fi
if [[ $profile != *-postgres ]]; then
    install_source "$rpc_app" local
fi
