#!/usr/bin/env bash
# The private directory is never inside the site or passed to a package hook.
set -euo pipefail
keys=$(mktemp -d)
trap 'rm -rf "$keys"' EXIT
(
    umask 077
    printf '%s\n' "${FEED_USIGN_KEY:?}" > "$keys/poxui.sec"
    printf '%s\n' "${FEED_APK_KEY:?}" > "$keys/poxui.key"
)
unset FEED_USIGN_KEY FEED_APK_KEY
cp tools/packages/keys/{poxui.pem,poxui.pub} "$keys/"
if [[ ${1:-} == --check ]]; then
    printf '%s\n' 'PoxUI package signing key check' > "$keys/challenge"
    usign -S -s "$keys/poxui.sec" -m "$keys/challenge"
    usign -V -p "$keys/poxui.pub" -m "$keys/challenge"
    openssl pkey -in "$keys/poxui.key" -pubout | cmp - "$keys/poxui.pem"
    exit 0
fi
python3 tools/packages/build.py "$RUNNER_TEMP/payload" "${RELEASE_TAG:?}" "$RUNNER_TEMP/site" "$keys"
# Keep matching source and notices available with each snapshot.
cp "$RUNNER_TEMP"/payload/{poxui-notices.tar.gz,poxui-source.tar.gz,BUILD_INFO.txt,SHA256SUMS} "$RUNNER_TEMP/site/"
