#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
name=${1:?service name required}
require_service_name "$name"
shift
apply=false
extra=()
for value in "$@"; do
    case $value in
        --apply) apply=true ;;
        --*) extra+=("$value") ;;
        *) extra+=("--$value") ;;
    esac
done
(( ${#extra[@]} )) || fail "Supply at least one component."
dir="services/$name"
[[ -d $dir && ! -L $dir && -f $dir/service.profile && ! -L $dir/service.profile ]] || fail "Expected a service generated with service.profile."
current=()
while IFS= read -r value || [[ -n $value ]]; do current+=("$value"); done < "$dir/service.profile"
(( ${#current[@]} )) || fail "Empty service profile."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for tree in before after; do
    mkdir "$work/$tree"
    cp go.mod "$work/$tree"
    cp -R dev "$work/$tree/"
done
(cd "$work/before" && bash dev/new-service.sh "$name" "${current[@]}" >/dev/null)
(cd "$work/after" && bash dev/new-service.sh "$name" "${current[@]}" "${extra[@]}" >/dev/null)
(cd "$work" && { git diff --no-index --no-renames --binary -- before/services after/services > change.patch || [[ $? == 1 ]]; })
if diff -qr "$work/before/$dir/internal" "$work/after/$dir/internal" >/dev/null; then
    fail "The requested components would not change the service wiring."
else
    [[ $? == 1 ]] || fail "Could not compare service wiring."
fi
[[ -s $work/change.patch ]] || fail "No new component."
cat "$work/change.patch"
git apply --check -p2 "$work/change.patch" || fail "Resolve the conflict in a separate branch. No service files were changed."
if [[ $apply == true ]]; then
    git apply -p2 "$work/change.patch"
    echo "Updated $name. Check the dependencies and run just check."
else
    echo "Preview only. Repeat with --apply to update $name."
fi
