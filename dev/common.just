set shell := ["bash", "-eu", "-o", "pipefail", "-c"]
set positional-arguments
export GOWORK := "off"
export GOTOOLCHAIN := "local"

_tools:
    go version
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

run name command="":
    @bash dev/service.sh run "$1" "$2"

test name:
    @bash dev/service.sh test "$1"

build name command="":
    @bash dev/service.sh build "$1" "$2"

image name command="":
    @bash dev/service.sh image "$1" "$2"

images:
    @bash dev/service.sh images

check:
    actionlint .github/workflows/ci.yml
    @bash dev/service.sh check
    @bash dev/boundaries.sh
    @files=$(gofmt -l services internal/platform {{ extra_go_dirs }}); if [[ -n "$files" ]]; then echo "$files"; exit 1; fi
    go mod tidy -diff
    go mod verify
    go vet ./...
    go vet -tags integration,smoke ./...
    golangci-lint run --build-tags integration,smoke ./...
    go test -count=1 ./...

evidence:
    @bash dev/evidence.sh

security:
    govulncheck ./...
    @bash dev/service.sh scan
