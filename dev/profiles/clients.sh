#!/usr/bin/env bash
set -euo pipefail

module=$1
package=$2
outbound=$3
names=$4
kind=$5

cat <<EOF
package $package

import (
EOF
if [[ $kind != worker ]]; then echo '"context"'; fi
if [[ $outbound == true ]]; then echo '"net/http"'; fi
printf '"time"\n\n"%s/internal/platform/bootstrap"\n' "$module"
if [[ $outbound == true ]]; then
    printf '"%s/internal/platform/httpclient"\n' "$module"
fi
if [[ -n $names ]]; then
    printf '"%s/internal/platform/grpcx"\n' "$module"
fi
echo ')'
echo 'type dependencies struct {'
if [[ $kind != worker ]]; then
    echo 'Validate func(context.Context,string)(bool,error)'
fi
if [[ $outbound == true ]]; then echo 'HTTP *http.Client'; fi
field() {
    awk -F- '{
        for (i = 1; i <= NF; i++) {
            if ($i !~ /^[a-z]/) printf "_"
            printf "%s%s", toupper(substr($i,1,1)), substr($i,2)
        }
        print "RPC"
    }' <<<"$1"
}
for peer in $names; do
    printf '%s grpcx.Peer\n' "$(field "$peer")"
done
cat <<EOF
}
func(d *dependencies) connect(app *bootstrap.App,local bool,timeout time.Duration)error{
EOF
if [[ $outbound == true ]]; then
    cat <<EOF
    client,err:=httpclient.Connect(app,timeout)
    if err!=nil{return err}
    d.HTTP=client
EOF
fi
for peer in $names; do
    target=$(field "$peer")
    prefix=$(printf %s "$peer" | tr '[:lower:]-' '[:upper:]_')
    cat <<EOF
    {
        peer,err:=grpcx.OpenPeer(app,local,"$prefix",timeout)
        if err!=nil{return err}
        d.$target=peer
    }
EOF
done
echo 'return nil'
echo '}'
