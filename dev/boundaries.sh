#!/usr/bin/env bash
set -euo pipefail

module=$(go list -m -f '{{.Path}}')
full_tags=${1-integration,smoke}
variants=('')
if [[ $full_tags == *,* ]]; then
    IFS=, read -r -a separate <<<"$full_tags"
    variants+=("${separate[@]}")
fi
if [[ -n $full_tags ]]; then variants+=("$full_tags"); fi
for tags in "${variants[@]}"; do
    go list -mod=readonly -tags "$tags" -f '{{.ImportPath}} {{join .Imports " "}}
{{.ImportPath}}#test {{join .TestImports " "}} {{join .XTestImports " "}}' ./... |
        awk -v root="$module/" '
        function reject() {
            print "Forbidden import: " $1 " -> " $i > "/dev/stderr"
            failed = 1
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
                if (from ~ /^internal\/platform(\/|$)/ && to ~ /^internal\/gen(\/|$)/) reject()
                if (test || src[1] != "services" || src[3] != "internal") continue
                layer = src[4]
                if (layer == "domain" || (layer == src[2] && layer ~ /^(catalog|orders)$/)) {
                    if (index(to "/", "services/" src[2] "/internal/" layer "/") != 1) reject()
                }
                adapter = dst[1] == "services" && dst[3] == "internal" ? dst[4] : ""
                if (layer ~ /^(httpapi|grpcserver)$/ &&
                    (adapter == "postgres" || to ~ /^internal\/platform\/pg/)) reject()
                if (layer == "postgres" && adapter ~ /^(httpapi|grpcserver)$/) reject()
            }
        }
        END { exit failed }
        '
    if [[ $tags != "$full_tags" ]]; then
        golangci-lint run --enable-only depguard --build-tags "$tags" ./...
    fi
done
