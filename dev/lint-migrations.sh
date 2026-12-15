#!/usr/bin/env bash
set -euo pipefail
base=$(git rev-parse --verify --end-of-options "$1^{commit}")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pathspec=':(glob)services/*/migrations/*.sql'
git diff --no-renames --name-only --diff-filter=A -z "$base" -- "$pathspec" >"$tmp/files"
git ls-files --others --exclude-standard -z -- "$pathspec" >>"$tmp/files"
[[ -s $tmp/files ]] || exit 0

image=$(yq -r '.services.db.image' dev/compose.yaml)
version=${image#*:}
squawk=(mise exec github:sbdchd/squawk@2.70.0 -- squawk)
if [[ ${GITHUB_ACTIONS:-} == true ]]; then
    squawk=(timeout 60s "${squawk[@]}")
fi

while IFS= read -r -d '' file; do
    [[ -f $file && ! -L $file ]] || continue
    awk -v mode="$tmp/transaction" '
        /^--/ && /\+goose/ {
            directive = $0
            gsub(/--/, "", directive)
            sub(/\+goose/, "", directive)
            gsub(/^[[:space:]]+|[[:space:]]+$/, "", directive)
            if (tolower(directive) == "down") down = 1
            if (tolower(directive) == "no transaction") no_tx = 1
        }
        !down { print }
        END { print (no_tx ? "--no-assume-in-transaction" : "--assume-in-transaction") > mode }
    ' "$file" >"$tmp/up.sql"
    read -r transaction <"$tmp/transaction"
    if "${squawk[@]}" --pg-version "${version%%[-@]*}" "$transaction" \
        --stdin-filepath "$file" --reporter json <"$tmp/up.sql" >"$tmp/report"; then
        printf 'Squawk found no issues in %q (Up)\n' "$file"
    else
        [[ -s $tmp/report ]] || exit 1
        jq -er '
            def escape: gsub("%"; "%25") | gsub("\r"; "%0D") | gsub("\n"; "%0A");
            .[] | "Squawk [\(.rule_name)] \(.message)" as $message |
            if env.GITHUB_ACTIONS == "true" then
                (.file | escape | gsub(":"; "%3A") | gsub(","; "%2C")) as $path |
                "::warning file=\($path),line=\(.line+1),col=\(.column+1)::\($message | escape)"
            else
                "\(.file):\(.line+1):\(.column+1): warning: \($message)"
            end
        ' "$tmp/report"
    fi
done <"$tmp/files"
