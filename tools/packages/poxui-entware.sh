#!/opt/bin/sh
# Stock Entware opkg does not enforce feed signatures. Verify before local install.
set -eu
umask 077
fail() { echo "PoxUI: $*" >&2; exit 1; }
base=https://n0namenull.github.io/poxui-packages
rollback=0
if [ "${1:-}" = --rollback ]; then rollback=1; shift; fi
[ "$#" = 1 ] || fail 'usage: poxui-entware.sh [--rollback] vX.Y.Z'
case "$1" in *[!v0-9.]*) fail 'invalid release tag' ;; esac
printf '%s\n' "$1" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || fail 'invalid release tag'
version=${1#v}-1
owner=/opt/share/poxui/package-owner
[ ! -L "$owner" ] || fail 'unexpected package owner link'
if [ -f "$owner" ]; then
    [ "$(cat "$owner")" = opkg ] || fail 'not an opkg installation'
else
    [ "$rollback" = 0 ] || fail 'rollback requires an installed package'
    for path in /opt/share/poxui/release /opt/bin/poxui /opt/etc/init.d/S99poxui; do
        [ ! -e "$path" ] && [ ! -L "$path" ] || fail 'remove the standalone installation first'
    done
fi
architectures=$(opkg print-architecture)
arch=$(printf '%s\n' "$architectures" | awk '$1 == "arch" && $2 ~ /^(x64-3\.2|aarch64-3\.10|armv7-3\.2|mipsel-3\.4|mips-3\.4)$/ {print $2}')
case "$arch" in
    x64-3.2) feed=x64-k3.2 ;;
    aarch64-3.10) feed=aarch64-k3.10 ;;
    armv7-3.2) feed=armv7sf-k3.2 ;;
    mipsel-3.4) feed=mipselsf-k3.4 ;;
    mips-3.4) feed=mipssf-k3.4 ;;
    *) fail 'unsupported or ambiguous Entware architecture' ;;
esac
work=$(mktemp -d /opt/tmp/poxui-ipk.XXXXXX)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
cd "$work"
fetch() { curl --proto '=https' --proto-redir '=https' -fsSL --connect-timeout 20 --max-time 300 "$1" -o "$2"; }
fetch "$base/keys/poxui.pem" poxui.pem
echo 'b1ae31fbfaecd1608e45b5fdcbb8dcaf5036ac000aa197d421c1fb66c637c8b4  poxui.pem' | sha256sum -c -
if [ "$rollback" = 1 ]; then base=$base/previous; fi
url=$base/entware/$feed
fetch "$url/Packages" Packages
fetch "$url/Packages.pem.sig" Packages.pem.sig
openssl dgst -sha256 -verify poxui.pem -signature Packages.pem.sig Packages
file=poxui_${version}_${arch}.ipk
field() { awk -v key="$1:" '$1 == key { n++; if (NF == 2) value=$2; else exit 1 } END { if (n == 1) print value; else exit 1 }' Packages; }
[ "$(field Package)" = poxui ] && [ "$(field Version)" = "$version" ] &&
    [ "$(field Architecture)" = "$arch" ] && [ "$(field Filename)" = "$file" ] || fail 'unexpected package identity'
digest=$(field SHA256sum)
printf '%s\n' "$digest" | grep -Eq '^[0-9a-f]{64}$' || fail 'invalid checksum'
fetch "$url/$file" "$file"
printf '%s  %s\n' "$digest" "$file" | sha256sum -c -
if [ "$rollback" = 1 ]; then
    opkg --force-downgrade install "$work/$file"
else
    opkg install "$work/$file"
fi
opkg status poxui | grep -Fxq "Version: $version" || fail 'requested version not installed'
