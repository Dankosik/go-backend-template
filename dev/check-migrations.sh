#!/usr/bin/env bash
set -euo pipefail
base=${1:?base commit required}
changes=$(git diff --no-renames --name-only --diff-filter=MDT "$base" -- 'services/*/migrations/*.sql')
if [[ -n $changes ]]; then
    legacy=services/orders/migrations/00001_drafts.sql
    if [[ $changes != "$legacy" || $(git rev-parse "$base:$legacy") != 8509a4926423ebaf7006a0b8e982ca5fa724726b ||
          $(git hash-object "$legacy") != 6ab723aa8f094d524077118441b635101a2fb7a2 ]]; then
        echo "Preserve existing SQL migrations and add a new revision instead: $changes" >&2
        exit 1
    fi
fi
