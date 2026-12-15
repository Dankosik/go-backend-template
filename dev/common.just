set shell := ["bash", "-eu", "-o", "pipefail", "-c"]
set positional-arguments
export GOWORK := "off"
export GOTOOLCHAIN := "local"

_tools:
    go version
    @v=$(go env GOVERSION); grep -Fxq "go = \"${v#go}\"" mise.toml && grep -Fq " golang:${v#go}-" build/Dockerfile || { echo "Align $v on PATH with the Go pins in mise.toml and build/Dockerfile." >&2; exit 1; }
    go env GOMODCACHE GOCACHE
    just --version
    golangci-lint --version
    govulncheck -version
    trivy --version
    docker version --format '{{'{{'}}.Server.Version}}'
    docker buildx version
    openssl version

add-service name:
    @bash dev/new-service.sh "$1"

test name:
    @bash dev/service.sh test "$1"

build name command="":
    @bash dev/service.sh build "$1" "$2"

image name command="":
    @bash dev/service.sh image "$1" "$2"

images:
    @bash dev/service.sh images

check: _static
    go test ./...

_fresh: _static
    go mod verify
    go test -count=1 ./...

_static:
    actionlint .github/workflows/ci.yml
    @bash dev/service.sh check
    @bash dev/boundaries.sh "{{ check_tags }}"
    @files=$(gofmt -l services internal/platform {{ extra_go_dirs }}); if [[ -n "$files" ]]; then echo "$files"; exit 1; fi
    go mod tidy -diff
    go vet ./...
    @if [[ -n "{{ check_tags }}" ]]; then go vet -tags "{{ check_tags }}" ./...; fi
    golangci-lint run --build-tags "{{ check_tags }}" ./...

evidence:
    @bash dev/evidence.sh

security:
    govulncheck ./...
    @bash dev/service.sh scan
