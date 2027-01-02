#!/bin/sh
# Run inside the disposable native OpenWrt or Entware integration container.
set -eu
[ -f /.dockerenv ] && [ -x /binaries/poxui ] || exit 1
case "$1" in
    entware)
        . /work/topology.sh
        ipt=/opt/sbin/iptables
        ;;
    openwrt)
        grep -F "$KP_OPENWRT_VERSION" /etc/openwrt_release
        mkdir -p /var/lock /var/run
        # The disposable router needs network tools, not LuCI or telephony.
        sed -i '/\/luci$/d; /\/telephony$/d; /\/routing$/d' /etc/opkg/distfeeds.conf
        . /opkg-retry.sh
        OPKG=$(command -v opkg)
        KP_OPKG_TMP=/tmp
        opkg_fetch update
        opkg_fetch install ip-full iptables-nft iptables-mod-tproxy curl nftables-json
        # A competing fw4 destination NAT rule must not win LAN DNS, even
        # when registered first. Nothing listens on the competing port.
        cat >/etc/config/https-dns-proxy <<'UCI'
config main 'config'
    option force_dns '1'
config https-dns-proxy
    option listen_addr '127.0.0.1'
    option listen_port '5053'
UCI
        nft -f - <<'NFT'
table inet fw4 {
    chain fixture_dns {
        type nat hook prerouting priority -100; policy accept;
        iifname "kp-lan" udp dport 53 redirect to :1053
        iifname "kp-lan" tcp dport 53 redirect to :1053
    }
}
NFT
        export POXUI_FW4_EVENTS=1
        ipt=$(command -v iptables)
        "$ipt" --version | grep -F '(nf_tables)'
        for side in lan wan; do
            ip netns add "$side"
            ip link add "kp-$side" type veth peer name eth0 netns "$side"
            ip link set "kp-$side" up
            ip -n "$side" link set eth0 up
        done
        ip addr add 192.0.2.1/24 dev kp-lan
        ip addr add 198.51.100.1/24 dev kp-wan
        ip -n lan addr add 192.0.2.2/24 dev eth0
        ip -n wan addr add 198.51.100.2/24 dev eth0
        ip -n lan route add default via 192.0.2.1
        ip -n wan route add default via 198.51.100.1
        echo 1 >/proc/sys/net/ipv4/ip_forward
        ;;
    *) exit 2 ;;
esac
ip -n lan link set lo up
ip -n wan link set lo up
ip -n wan addr add 203.0.113.81/32 dev lo
for fixture_ip in 203.0.113.83 203.0.113.84 203.0.113.85; do
    ip -n wan addr add "$fixture_ip/32" dev lo
    ip route add "$fixture_ip/32" via 198.51.100.2 dev kp-wan
done
ip route add unreachable 203.0.113.81/32
umask 077
mkdir /tmp/micro
cd /tmp/micro
cat /proc/sys/kernel/random/uuid >token
cat >peer.json <<'JSON'
{"inbounds":[{"type":"vless","listen":"198.51.100.2","listen_port":18081,"users":[{"uuid":"11111111-2222-3333-4444-555555555555"}]}],"outbounds":[{"type":"direct"}]}
JSON
cat >fixture.yaml <<'YAML'
lan: {interface: kp-lan, wan: kp-wan}
api: {listen: '127.0.0.1:8086', token_file: /tmp/micro/token}
dns: {listen: '0.0.0.0:5354', upstreams: ['udp://198.51.100.2:53']}
intercept: {mode: tproxy}
geoip: {databases: [{id: dbip, enabled: false}]}
connections:
  - {id: proxy, type: link, link: 'vless://11111111-2222-3333-4444-555555555555@198.51.100.2:18081?type=tcp&security=none'}
groups:
  - {name: test, target: proxy, entries: ['203.0.113.81']}
networks:
  - {name: LAN, cidr: 192.0.2.0/24, mode: split}
YAML
cp fixture.yaml config.yaml
ip netns exec wan /binaries/peer /tmp/micro/peer.json &
peer=$!
ip netns exec wan /binaries/probe serve-geo &
server=$!
/binaries/poxui -config /tmp/micro/config.yaml -rule-sets /tmp/micro/rules -watch 1s \
    -iptables "$ipt" -iptables-restore "$ipt-restore" &
daemon=$!
managed=
cleanup() {
    rc=$?
    trap - EXIT
    if [ -n "$managed" ]; then
        if [ "$rc" != 0 ] && [ -f "$journal_dir/system.jsonl" ]; then
            tail -n 25 "$journal_dir/system.jsonl" >&2
        fi
        service_cmd stop || rc=1
        service_cleanup || rc=1
    fi
    if [ -n "$daemon" ]; then
        kill "$daemon" 2>/dev/null || :
    fi
    kill "$peer" "$server" 2>/dev/null || :
    wait
    exit "$rc"
}
trap cleanup EXIT
ready() {
    curl -fsS --max-time 3 -H "Authorization: Bearer $(cat token)" http://127.0.0.1:8086/api/status | grep -Eq '"firewall"[[:space:]]*:[[:space:]]*true' &&
        "$ipt" -w -t mangle -C PREROUTING -j POXUI_UDP && test -s /tmp/leaf.der
}
wait_ready() {
    for i in $(seq 1 30); do
        kill -0 "$daemon" "$peer" "$server"
        if ready; then return; fi
        sleep 1
    done
    exit 1
}
wait_ready
ip netns exec lan /binaries/probe
if [ "$1" = openwrt ]; then
    for proto in udp tcp; do
        nft -n list chain ip poxui_dns dns | grep -Eq "$proto dport 53 counter packets [1-9]"
    done
    nft delete table ip poxui_dns
    for i in $(seq 1 15); do
        nft list chain ip poxui_dns dns >/dev/null 2>&1 && break
        sleep 1
    done
    nft list chain ip poxui_dns dns
fi
"$ipt" -w -t mangle -D PREROUTING -j POXUI_UDP
wait_ready
ip netns exec lan /binaries/probe
"$ipt" -w -t nat -nvxL POXUI_TCP | awk '$1+0>0 && $3=="REDIRECT" {hit=1} END {exit !hit}'
"$ipt" -w -t mangle -nvxL POXUI_UDP | awk '$1+0>0 && $3=="TPROXY" {hit=1} END {exit !hit}'
echo 'PASS: micro VLESS, DNS, HTTP, HTTPS, TCP/UDP interception and firewall recovery'

# Use the platform controller for the Geo lifecycle, with the installed YAML
# and snapshot locations. The direct-launch smoke above remains independent.
kill -TERM "$daemon"
wait "$daemon"
daemon=
case "$1" in
    openwrt)
        if nft list table ip poxui_dns >/dev/null 2>&1; then
            echo 'PoxUI DNS hook survived shutdown' >&2
            exit 1
        fi
        nft -n list chain inet fw4 fixture_dns | grep -q 'redirect to :1053'
        nft flush chain inet fw4 fixture_dns
        nft delete chain inet fw4 fixture_dns
        rm /etc/config/https-dns-proxy
        unset POXUI_FW4_EVENTS
        config_dir=/etc/poxui; journal_dir=/var/lib/poxui/journal
        ;;
    entware) config_dir=/opt/etc/poxui; journal_dir=/opt/var/lib/poxui/journal ;;
esac
. /platform-service.sh
managed=1
service_prepare
mkdir -p "$config_dir"
# The direct launch can migrate config.yaml to a manifest whose objects
# belong to /tmp/micro. Start the installed service from the original YAML.
cp fixture.yaml "$config_dir/config.yaml"
service_cmd start
active_pid() {
    read -r state pid </var/run/poxui/startup-state || return 1
    [ "$state" = active ] && [ -n "$pid" ] && kill -0 "$pid" && ready || return 1
    printf '%s\n' "$pid"
}
before=$(active_pid)
ip netns exec lan /binaries/probe geo-check off
/binaries/probe geo-apply initial
ip netns exec lan /binaries/probe geo-check initial
/binaries/probe geo-apply refresh
ip netns exec lan /binaries/probe geo-check refresh
service_cmd restart
after=$(active_pid)
[ "$before" != "$after" ]
ip netns exec lan /binaries/probe geo-check refresh
ip netns exec lan /binaries/probe
echo "PASS: $1 GeoSite and GeoIP Apply, refreshed routing and service restart ($before -> $after)"
