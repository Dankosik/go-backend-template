import 'dev/common.just'

check_tags := "integration,smoke"
go_dirs := "services internal/platform internal/shared internal/clients tests"
shared_packages := "internal/shared/productid"

default:
    @just --list

doctor: _tools
    buf --version
    goose --version
    docker compose version
    jq --version
    yq --version

new-project module name destination:
    @bash dev/new-project.sh "$1" "$2" "$3"

upgrade-project project name:
    @bash dev/upgrade-project.sh "$1" "$2"

check-starter mode="smoke":
    @bash dev/check-starter.sh "$1"

check-profiles mode="full":
    @bash dev/check-profiles.sh "$1"

add-component name +components:
    @bash dev/add-component.sh "$@"

run-many *services:
    @bash dev/local-stack.sh run "$@"

check-five:
    @bash dev/local-stack.sh check

up:
    docker compose -f dev/compose.yaml up -d --wait db
    @bash dev/postgres.sh

telemetry:
    docker compose -f dev/compose.yaml up -d --wait collector

down:
    docker compose -f dev/compose.yaml --profile telemetry down

run name command="":
    @bash dev/local.sh run "$1" "$2"

migrate name:
    @bash dev/local.sh migrate "$1"

seed:
    docker compose -f dev/compose.yaml exec -T db psql -U catalog_migrator -d catalog <dev/postgres/seed-catalog.sql

demo:
    @bash dev/demo.sh

fmt:
    gofmt -w {{ go_dirs }}
    buf format -w

generate:
    buf generate

contracts base="HEAD":
    @bash dev/contracts.sh "$1"

lint-migrations base="HEAD":
    @bash dev/lint-migrations.sh "$1" || echo '::warning::Squawk could not finish reviewing new migrations.' >&2

integration:
    @bash dev/test-stack.sh integration

smoke:
    @source dev/service.sh; reset_smoke
    @just _shop-smoke smoke

smoke-runtime:
    @just _shop-smoke runtime

_shop-smoke mode:
    @source dev/service.sh; export CATALOG_IMAGE ORDERS_IMAGE; CATALOG_IMAGE=$(image_id catalog); ORDERS_IMAGE=$(image_id orders); bash dev/test-stack.sh "$1"

matrix base:
    @bash dev/matrix.sh "$1"

rehearse plan:
    @bash dev/rehearse.sh "$1"

verify base="HEAD":
    just _fresh
    just contracts "$1"
    just lint-migrations "$1"
    go test -count=1 -race ./...
    just integration
    @bash dev/check-starter.sh auto "$1"
    @git diff --quiet "$1" -- dev/profiles dev/check-profiles.sh dev/new-service.sh dev/http/main.go.tmpl internal/platform api/proto/example || { [[ $? == 1 ]] && just check-profiles check; }
    just images
    just smoke
    just smoke-runtime
    just security

pr base:
    @base=$(git rev-parse --verify --end-of-options "$1^{commit}"); [[ $base == "$1" ]] || { echo "Provide the full PR base commit SHA." >&2; exit 2; }
    shellcheck -x dev/*.sh dev/profiles/*.sh
    just doctor
    just verify "$1"
    just matrix "$1"
    just evidence
    @printf '%s\n' "$1" >bin/evidence/base-sha
