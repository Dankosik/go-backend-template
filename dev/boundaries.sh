#!/usr/bin/env bash
set -euo pipefail

export GOWORK=off GOTOOLCHAIN=local LC_ALL=C
full_tags=${1-integration,smoke}
variants=('')
if [[ $full_tags == *,* ]]; then
    IFS=, read -r -a separate <<<"$full_tags"
    variants+=("${separate[@]}")
fi
if [[ -n $full_tags ]]; then variants+=("$full_tags"); fi

if [[ ${2:-} == --review ]]; then
    golangci-lint config verify -c dev/golangci.review.yml
    for tags in "${variants[@]}"; do
        echo "Reviewing tags=${tags:-default}"
        golangci-lint run -c dev/golangci.review.yml --issues-exit-code 0 --build-tags="$tags" ./...
    done
    exit 0
fi

cd -P .
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
golangci-lint config verify -c .golangci.yml
module=$(go list -m -f '{{.Path}}')
shared=$(just --evaluate shared_packages)
result=0

analyze_build() {
    local tags=$1
    printf 'Checking %s/%s CGO_ENABLED=%s tags=%s\n' "$(go env GOOS)" "$(go env GOARCH)" "$(go env CGO_ENABLED)" "${tags:-default}"
    go list -mod=readonly -tags="$tags" -f '{{.ImportPath}} {{join .Imports " "}}
{{.ImportPath}}#test {{join .TestImports " "}} {{join .XTestImports " "}}
{{range .GoFiles}}{{$.Dir}}/{{.}}
{{end}}{{range .CgoFiles}}{{$.Dir}}/{{.}}
{{end}}{{range .TestGoFiles}}{{$.Dir}}/{{.}}
{{end}}{{range .XTestGoFiles}}{{$.Dir}}/{{.}}
{{end}}' ./... |
        awk -v root="$module/" -v dir="$PWD/" -v files="$tmp/selected" -v shared="$shared" '
        BEGIN {
            n = split(shared, paths, " ")
            for (i = 1; i <= n; i++) approved[paths[i]] = 1
        }
        function reject() {
            print "Forbidden import: " $1 " -> " $i > "/dev/stderr"
            failed = 1
        }
        index($0, dir) == 1 {
            print substr($0, length(dir)+1) >> files
            next
        }
        {
            from = substr($1, length(root)+1)
            test = sub(/#test$/, "", from)
            split(from, src, "/")
            for (i = 2; i <= NF; i++) {
                if ($i != substr(root, 1, length(root)-1) && index($i, root) != 1) continue
                to = substr($i, length(root)+1)
                split(to, dst, "/")
                if (dst[1] == "services" && (src[1] != "services" || src[2] != dst[2])) reject()
                if (from ~ /^internal\/platform(\/|$)/ && to ~ /^internal\/(gen|shared|clients)(\/|$)/) reject()
                if (from ~ /^internal\/shared(\/|$)/ && !(test && from == to)) reject()
                if (from ~ /^internal\/clients\// && to ~ /^internal\/clients\// && src[3] != dst[3]) reject()
                if (!test && from !~ /^internal\/platform\// && to ~ /^internal\/platform\/(testkit|pgtest|logtest)(\/|$)/) reject()
                if (test || src[1] != "services" || src[3] != "internal") continue
                layer = src[4]
                if (layer == "domain" || (layer == src[2] && layer ~ /^(catalog|orders)$/)) {
                    if (to ~ /^internal\/shared\// && to in approved) continue
                    if (index(to "/", "services/" src[2] "/internal/" layer "/") != 1) reject()
                }
                adapter = dst[1] == "services" && dst[3] == "internal" ? dst[4] : ""
                if (layer ~ /^(httpapi|grpcserver)$/ &&
                    (adapter == "postgres" || to ~ /^internal\/clients\// || to ~ /^internal\/platform\/(pg|bootstrap(\/|$)|worker(\/|$))/)) reject()
                if (layer == "postgres" && adapter ~ /^(httpapi|grpcserver)$/) reject()
            }
        }
        END { exit failed }
        ' || result=1
    go vet -mod=readonly -tags="$tags" ./... || result=1
    golangci-lint run -c .golangci.yml --build-tags="$tags" ./... || result=1
}

for tags in "${variants[@]}"; do
    analyze_build "$tags"
done
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 analyze_build ''

if [[ -e .git ]]; then
    git ls-files -z --cached --others --exclude-standard -- '*.go' go.mod '*/go.mod' |
        while IFS= read -r -d '' file; do
            if [[ -f $file ]]; then printf '%s\n' "$file"; fi
        done | sort -u >"$tmp/expected"
    printf 'go.mod\n' >>"$tmp/selected"
    sort -u "$tmp/selected" >"$tmp/actual"
    diff -u "$tmp/expected" "$tmp/actual" || result=1
fi
exit "$result"
