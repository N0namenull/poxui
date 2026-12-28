#!/bin/sh
# Runs only in the network-isolated disposable router. No init or firewall daemon.
set -eu
mode=$1
previous=$2
current=$3
manager=opkg
prefix=/usr
etc=/etc
controller=/etc/init.d/poxui
[ -d /deps ] && [ -d /current ] && [ -d /previous ] || exit 2
[ "$(cat /sys/fs/cgroup/memory.max)" = 134217728 ]
[ "$(cat /sys/fs/cgroup/memory.swap.max)" = 0 ]
mkdir -p /var/lock /var/run /tampered

fail() { echo "PoxUI $mode: $*" >&2; exit 1; }
absent() {
    for path do
        if [ -e "$path" ] || [ -L "$path" ]; then fail "unexpected $path"; fi
    done
}

case $mode in
    entware)
        prefix=/opt
        etc=/opt/etc
        controller=/opt/etc/init.d/S99poxui
        export PATH=/opt/bin:/opt/sbin:$PATH
        mkdir -p /opt/etc/init.d /opt/lib/opkg /opt/tmp /opt/var/lock
        tar -xzOf /deps/opkg_*.ipk ./data.tar.gz | tar -xzC /
        cat >/opt/etc/opkg.conf <<'EOF'
dest root /
dest ram /opt/tmp
lists_dir ext /opt/var/opkg-lists
option tmp_dir /opt/tmp
arch all 100
arch x64-3.2 160
EOF
        [ "$(command -v opkg)" = /opt/bin/opkg ]
        opkg install /deps/*.ipk
        # The container has no network. Serve the mounted files for the exact
        # production URLs so the real client checks signatures and version pins.
        cat >/opt/bin/curl <<'EOF'
#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
    case "$1" in
        https://*) url=$1 ;;
        -o) shift; dest=$1 ;;
    esac
    shift
done
base=https://n0namenull.github.io/poxui-packages
case "$url" in
    "$base/keys/poxui.pem") cp /keys/poxui.pem "$dest" ;;
    "$base/entware/x64-k3.2/"*) cp "$TEST_FEED/${url##*/}" "$dest" ;;
    "$base/previous/entware/x64-k3.2/"*) cp "/previous/${url##*/}" "$dest" ;;
    *) exit 22 ;;
esac
EOF
        chmod 755 /opt/bin/curl
        ;;
    opkg)
        cat >/etc/opkg/distfeeds.conf <<'EOF'
src/gz core file:///deps/core
src/gz kmods file:///deps/kmods
EOF
        opkg update
        opkg install iptables-nft
        opkg-key add /keys/poxui.pub
        ;;
    apk)
        manager=apk
        printf '%s\n' /deps/core/packages.adb /deps/kmods/packages.adb >/etc/apk/repositories.d/distfeeds.list
        apk add iptables-nft
        cp /keys/poxui.pem /etc/apk/keys/
        ;;
    *) fail "unknown platform" ;;
esac

binary=$prefix/bin/poxui
share=$prefix/share/poxui
owner=$share/package-owner
config=$etc/poxui/config.yaml
token=$etc/poxui/token
geo=$config.geo/geosite.dat

# Entware opkg does not authenticate feeds. Hand it only the local file matching
# the OpenSSL-authenticated index. Also bind opkg's explicit rollback to its hash.
verify_entware() {
    openssl dgst -sha256 -verify /keys/poxui.pem -signature "$1/Packages.pem.sig" "$1/Packages"
}
check_ipk() {
    set -- "$1/Packages" "$1"/*.ipk
    [ "$#" = 2 ]
    [ "$(awk '$1 == "Filename:" {print $2}' "$1")" = "${2##*/}" ]
    expected=$(awk '$1 == "SHA256sum:" {print $2}' "$1")
    actual=$(sha256sum "$2")
    [ "${actual%% *}" = "$expected" ] || fail 'IPK checksum mismatch'
}

select_feed() {
    feed=$1
    case $mode in
        entware) verify_entware "$feed"; check_ipk "$feed" ;;
        opkg)
            echo "src/gz poxui file://$feed" >/etc/opkg/customfeeds.conf
            opkg update
            # opkg update can exit zero even when it discarded a bad signature.
            [ -s /var/opkg-lists/poxui ]
            ;;
        apk)
            echo "$feed/packages.adb" >/etc/apk/repositories.d/customfeeds.list
            apk verify "$feed/packages.adb" "$feed"/*.apk
            ;;
    esac
}
install_poxui() {
    case $mode in
        entware)
            tag=$current
            if [ "$feed" = /previous ]; then tag=$previous; fi
            TEST_FEED=$feed /bin/sh /deps/client.sh "v$tag"
            ;;
        opkg) opkg install poxui ;;
        apk) apk add poxui ;;
    esac
}
remove_poxui() {
    if [ "$manager" = apk ]; then apk del poxui; else opkg remove poxui; fi
}
not_installed() {
    if [ "$manager" = apk ]; then
        if apk info -e poxui; then fail 'APK still installed'; fi
        absent /usr/lib/poxui/poxui /usr/lib/poxui/init.d/poxui /usr/lib/poxui/package-owner
    elif opkg status poxui | grep -q '^Status: .* installed$'; then
        fail 'IPK still installed'
    fi
    absent "$owner"
}
installed() {
    if [ "$manager" = apk ]; then
        apk info -e "poxui=$1-r1"
        [ -L "$binary" ] && [ -L "$controller" ] && [ -L "$owner" ] || fail 'missing activation links'
    else
        opkg status poxui >/tmp/status
        grep -Fxq "Version: $1-1" /tmp/status
        grep -q '^Status: .* installed$' /tmp/status
    fi
    [ "$(cat "$owner")" = "$manager" ]
    [ -s "$config" ]
    [ -s "$controller" ]
    if [ "$mode" = entware ]; then
        [ ! -x "$controller" ] || fail 'rc.unslung autostart unexpectedly enabled'
    else
        [ -x "$controller" ]
        absent /etc/rc.d/*poxui
    fi
    if pidof poxui; then fail 'unexpected running daemon'; fi
    "$binary" -dry-run -config "$config" >/dev/null
}
retained() {
    [ "$(sha256sum "$config" "$token" "$geo")" = "$saved" ] || fail 'user data changed'
}

echo 'Reject a modified feed before installing anything'
if [ "$manager" = apk ]; then
    ln -s /current/*.apk /tampered/
    cp /deps/packages.adb /tampered/
    echo /tampered/packages.adb >/etc/apk/repositories.d/customfeeds.list
    if apk verify /tampered/packages.adb; then fail 'accepted foreign signature'; fi
    if apk add poxui; then fail 'installed from foreign index'; fi
else
    sed 's/^Version: .*/Version: 999.0.0-1/' /current/Packages >/tampered/Packages
    if [ "$mode" = entware ]; then
        cp /current/Packages.pem.sig /tampered/
        if verify_entware /tampered; then fail 'accepted forged index'; fi
        if TEST_FEED=/tampered /bin/sh /deps/client.sh "v$current"; then fail 'client accepted forged index'; fi
        if TEST_FEED=/current /bin/sh /deps/client.sh "v$previous"; then fail 'client ignored version pin'; fi
        cp /current/Packages /tampered/
        for package in /current/*.ipk; do echo corrupted > "/tampered/${package##*/}"; done
        if TEST_FEED=/tampered /bin/sh /deps/client.sh "v$current"; then fail 'client accepted modified IPK'; fi
    else
        ln -s /current/*.ipk /tampered/
        cp /current/Packages.sig /tampered/
        gzip -c /tampered/Packages >/tampered/Packages.gz
        echo 'src/gz poxui file:///tampered' >/etc/opkg/customfeeds.conf
        opkg update || :
        absent /var/opkg-lists/poxui
        if opkg install poxui; then fail 'installed from forged index'; fi
    fi
fi
not_installed
absent "$config" "$binary" "$controller"

echo "Fresh install $previous"
select_feed /previous
install_poxui
installed "$previous"
original=$(sha256sum "$binary" "$controller")
printf '\n# retained user configuration\n' >>"$config"
mkdir -p "$config.geo"
printf '%s\n' 'synthetic-package-test-token' >"$token"
chmod 600 "$token"
printf '%s\n' 'unselected test snapshot' >"$geo"
saved=$(sha256sum "$config" "$token" "$geo")

echo "Upgrade to $current"
select_feed /current
case $mode in
    entware) install_poxui ;;
    opkg) opkg upgrade poxui ;;
    apk) apk add --upgrade poxui ;;
esac
installed "$current"
retained

echo "Roll back to $previous"
select_feed /previous
if [ "$manager" = apk ]; then
    apk add "poxui=$previous-r1"
elif [ "$mode" = entware ]; then
    TEST_FEED=/current /bin/sh /deps/client.sh --rollback "v$previous"
else
    opkg-key verify /previous/Packages.sig /previous/Packages
    check_ipk /previous
    opkg --force-downgrade install /previous/*.ipk
fi
installed "$previous"
[ "$(sha256sum "$binary" "$controller")" = "$original" ] || fail 'rollback payload mismatch'
retained

# Reuse the real rollback payload to represent a bootstrap-managed installation.
cp "$binary" /tmp/standalone-binary
cp "$controller" /tmp/standalone-controller
echo 'Remove without purging user data'
remove_poxui
not_installed
absent "$binary" "$controller" /etc/rc.d/*poxui
retained

echo 'Reject takeover of the bootstrap installation'
mkdir -p "$share" "${controller%/*}" "${binary%/*}"
mv /tmp/standalone-binary "$binary"
mv /tmp/standalone-controller "$controller"
chmod 755 "$binary" "$controller"
printf 'current v%s\nprevious none\nvariant micro\n' "$previous" >"$share/release"
standalone=$(sha256sum "$binary" "$controller" "$share/release")
check_standalone() {
    absent "$owner"
    [ ! -L "$binary" ]
    [ ! -L "$controller" ]
    [ -x "$controller" ]
    [ "$(sha256sum "$binary" "$controller" "$share/release")" = "$standalone" ] || fail 'bootstrap files changed'
    retained
}
select_feed /current
if [ "$mode" = entware ]; then
    if opkg install /current/*.ipk; then fail 'opkg accepted owner conflict'; fi
fi
if install_poxui; then
    [ "$manager" = apk ] || fail 'opkg accepted owner conflict'
fi
check_standalone
# apk may unpack and register the private payload despite a failed pre-install.
if [ "$manager" = apk ] && apk info -e poxui; then remove_poxui; fi
not_installed
check_standalone
