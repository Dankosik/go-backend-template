set shell := ["bash", "-eu", "-o", "pipefail", "-c"]
set positional-arguments
export GOWORK := "off"
export GOTOOLCHAIN := "local"

default:
    @just --list

doctor:
    go version
    just --version
    buf --version
    goose --version
    golangci-lint --version
    govulncheck -version
    trivy --version
    docker version --format '{{'{{'}}.Server.Version}}'
    docker compose version
    docker buildx version
    openssl version
    jq --version

up:
    docker compose -f dev/compose.yaml up -d --wait db

telemetry:
    docker compose -f dev/compose.yaml up -d --wait collector

down:
    docker compose -f dev/compose.yaml --profile telemetry down

migrate name:
    @bash dev/service.sh migrate "$1"

seed:
    docker compose -f dev/compose.yaml exec -T db psql -U catalog_migrator -d catalog <dev/postgres/seed-catalog.sql

run name:
    @bash dev/service.sh run "$1"

test name:
    @bash dev/service.sh test "$1"

build name:
    @bash dev/service.sh build "$1"

image name:
    @bash dev/service.sh image "$1"

images:
    @bash dev/service.sh images

demo:
    @bash dev/demo.sh

fmt:
    gofmt -w services internal/platform tests
    buf format -w

check:
    @bash dev/service.sh check
    @files=$(gofmt -l services internal/platform tests); if [[ -n "$files" ]]; then echo "$files"; exit 1; fi
    go mod tidy -diff
    go mod verify
    go vet ./...
    golangci-lint run --build-tags integration,smoke ./...
    go test -count=1 ./...

generate:
    buf generate

contracts base="HEAD":
    @bash dev/contracts.sh "$1"

integration:
    @bash dev/test-stack.sh integration

# Uses the images built by 'just images'.
smoke:
    @bash dev/test-stack.sh smoke

# Test candidate images against images built from a supported Git revision.
matrix base:
    @bash dev/matrix.sh "$1"

evidence:
    @bash dev/evidence.sh

security:
    govulncheck ./...
    @bash dev/service.sh scan

verify base="HEAD":
    just check
    just contracts "$1"
    go test -count=1 -race ./...
    just integration
    just images
    just smoke
    just security

# Repeat the PR job from a clean checkout with the full base commit SHA.
pr base:
    @base=$(git rev-parse --verify --end-of-options "$1^{commit}"); [[ $base == "$1" ]] || { echo "Provide the full PR base commit SHA." >&2; exit 2; }
    shellcheck dev/*.sh
    just doctor
    just verify "$1"
    just matrix "$1"
    just evidence
    @printf '%s\n' "$1" >bin/evidence/base-sha
