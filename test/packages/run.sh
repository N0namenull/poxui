#!/usr/bin/env bash
# Historical fixtures are usable only in this unprivileged, ephemeral-key test.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
keys=$work/keys
mkdir -m 700 "$keys"
usign -G -s "$keys/poxui.sec" -p "$keys/poxui.pub" -c 'PoxUI CI only'
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:prime256v1 -out "$keys/poxui.key"
openssl pkey -in "$keys/poxui.key" -pubout -out "$keys/poxui.pem"

fixture() {
    local tag=$1 digest=$2 dest=$work/$1
    shift 2
    mkdir "$dest"
    gh release download "$tag" --repo N0namenull/poxui --dir "$dest" -p SHA256SUMS -p S99poxui -p poxui.openwrt "$@"
    printf '%s  %s\n' "$digest" "$dest/SHA256SUMS" | sha256sum -c -
}
fixture v0.1.3 bada4f592e3100bbb0c11977fe395ef14bb5daa08d66bb9935526fd2e9f28153 -p poxui-micro-linux-amd64
python3 tools/packages/build.py "$work/v0.1.3" v0.1.3 "$work/old" "$keys" --smoke-only
if [[ -n ${RELEASE_TAG:-} ]]; then
    python3 tools/packages/fetch.py "$RELEASE_TAG" "$work/$RELEASE_TAG"
else
    RELEASE_TAG=v0.1.4
    fixture "$RELEASE_TAG" e630f76a5d5e7ab18717e2ccbc5af41c189910140f9a56decc7a1c8612c45e09 -p 'poxui-micro-linux-*'
fi
python3 tools/packages/build.py "$work/$RELEASE_TAG" "$RELEASE_TAG" "$work/current" "$keys"
unset GH_TOKEN
bash test/packages/smoke.sh "$work/current" "$work/old"
