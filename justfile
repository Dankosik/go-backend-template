import 'dev/common.just'

extra_go_dirs := "tests"

default:
    @just --list

doctor: _tools
    buf --version
    goose --version
    docker compose version
    jq --version
    yq --version
    @pin=$(yq -p=toml -o=yaml '.tools.go' mise.toml); grep -Fq " golang:$pin-" build/Dockerfile || { echo "Align the Go versions in mise.toml and build/Dockerfile." >&2; exit 1; }

new-project module name destination:
    @bash dev/new-project.sh "$1" "$2" "$3"

upgrade-project project name:
    @bash dev/upgrade-project.sh "$1" "$2"

check-starter:
    @bash dev/check-starter.sh

up:
    docker compose -f dev/compose.yaml up -d --wait db
    @bash dev/postgres.sh

telemetry:
    docker compose -f dev/compose.yaml up -d --wait collector

down:
    docker compose -f dev/compose.yaml --profile telemetry down

migrate name:
    @bash dev/service.sh migrate "$1"

seed:
    docker compose -f dev/compose.yaml exec -T db psql -U catalog_migrator -d catalog <dev/postgres/seed-catalog.sql

demo:
    @bash dev/demo.sh

fmt:
    gofmt -w services internal/platform tests
    buf format -w

generate:
    buf generate

contracts base="HEAD":
    @bash dev/contracts.sh "$1"

integration:
    @bash dev/test-stack.sh integration

smoke:
    @source dev/service.sh; reset_smoke
    @source dev/service.sh; export CATALOG_IMAGE ORDERS_IMAGE; CATALOG_IMAGE=$(image_id catalog); ORDERS_IMAGE=$(image_id orders); bash dev/test-stack.sh smoke

matrix base:
    @bash dev/matrix.sh "$1"

rehearse plan:
    @bash dev/rehearse.sh "$1"

verify base="HEAD":
    just check
    just contracts "$1"
    go test -count=1 -race ./...
    just integration
    just check-starter
    just images
    just smoke
    just security

pr base:
    @base=$(git rev-parse --verify --end-of-options "$1^{commit}"); [[ $base == "$1" ]] || { echo "Provide the full PR base commit SHA." >&2; exit 2; }
    shellcheck dev/*.sh
    just doctor
    just verify "$1"
    just matrix "$1"
    just evidence
    @printf '%s\n' "$1" >bin/evidence/base-sha
