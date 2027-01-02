# User guide

PoxUI Micro keeps five working sections: Overview, Connection, Rules, Clients and Settings. Changes share one draft until **Apply**.

## Access the panel { #access-the-panel }

Open the router's LAN IP or local name from the same private subnet as `lan.interface`. By default this opens the panel without a token. The check uses the actual client and router socket addresses, not the list in **Clients**. Other local networks require a token. Public peers are denied even with a token.

**All devices on that subnet can read the VLESS link and change DNS, rules and Geneva.** On a shared network enable **Settings → Require a token on the primary LAN** (`api.require_token: true`). A configured `api.no_token_from` list replaces automatic access with the original restricted exceptions; remove it to require a token everywhere. Changing panel access or LAN interfaces requires the token. Use `poxui --url` and `poxui --key` with `--config` for a non-default path. Keep the token private.

### Panel HTTPS { #panel-https }

Use HTTPS whenever the panel is reachable beyond a trusted local machine. Configure the panel certificate and key in YAML and open the HTTPS URL. Do not expose the management port to WAN or untrusted networks. Same-origin authentication and configured no-token CIDRs do not make an untrusted network safe.

## 1. Inspect Overview

Overview shows interception and DNS state, connection/group/device counts, and live traffic rates. A reachable panel or process does not prove interception. In `management-only` mode, interception is inactive until configuration is corrected and applied.

## 2. Add the VLESS connection { #vless-connection }

1. Open **Connection** and paste exactly one `vless://` link.
2. Check the transport: TCP/RAW, WebSocket, gRPC, HTTP/H2, HTTPUpgrade, XHTTP/SplitHTTP or QUIC. The link controls security (plain, TLS or REALITY). QUIC requires TLS without extra keys or packet disguises. XHTTP with Vision requires VLESS encryption. The embedded engine does not implement mKCP or Xray-specific XHTTP `downloadSettings`.
3. Optionally enter a display name, then add or replace the connection.
4. Use the switch to disable/enable it in the draft. Replacing the link retains its ID so group, client and DNS references remain valid.

VLESS links with REALITY may include `spx`. The engine ignores the SpiderX path and does not emulate Xray's path behavior.

Do not share real links: they contain credentials and server details. There is one connection only; subscriptions, failover and WireGuard imports are not supported.

## 3. Choose destinations

In **Rules → Services**, select **YouTube**, **Telegram** and **AI services**, choose the active VLESS connection, then **Add selected → Apply**. No downloads are needed. Each starter list becomes an editable group. Telegram includes [IPv4 ranges](https://core.telegram.org/resources/cidr.txt); AI includes ChatGPT, Claude, Gemini, DeepSeek and others. Lists are not exhaustive and saved entries do not automatically update.

In **Rules → Add group**, search for GeoSite categories or GeoIP countries, select a route and Apply. Use separate groups for categories, countries and manual entries. The router downloads the lists on startup and checks GitHub daily. No file upload is required. Each country shows its subnet count. Countries that would exceed the [shared limit](development.md#experimental-geosite-and-geoip) are greyed out, even if one country alone exceeds it.

**Settings → GeoSite and GeoIP** shows the next check or retry for each source. A failed update keeps the working rules. Previously imported files remain pinned: choose **Enable auto-update → Apply** to switch. **Revision and manual import** lets you pin a custom file instead. Disabling a source removes its selections from the draft and stops updates after Apply.

To edit a group manually, expand its entries:

- **Domain:** plain names and supported domain suffix forms; a domain rule can also match subdomains.
- **IP/CIDR:** explicit IPv4 addresses or prefixes.
- **UDP ports:** individual destination ports or ranges, excluding 53 and 443; requires TPROXY.

Choose VLESS, **Direct** or **Block**. Global Block groups run before client or network policies. Disabled groups and entries remain saved but inactive.

Domain matching uses TLS SNI/HTTP Host where available. Without a readable name, recent bounded DNS observations can supply an IPv4 fallback. Test shared/CDN destinations carefully.

## 4. Assign networks and clients

**Clients** determines which devices use the destinations in **Rules**. With no networks configured, use **Enable Split** for the detected primary IPv4 LAN or add a subnet manually. Review the subnet before applying.

- **Split:** evaluate groups, then use direct routing or Geneva discovery if enabled. With Geneva enabled, discovery covers Split traffic after explicit rules even with no groups.
- **Full tunnel:** send participating TCP and UDP through VLESS without Split groups.
- **Off:** do not route the client through VLESS.

A client override is identified by MAC address and takes precedence over its network policy. Keep at least one known management client able to reach the panel while testing.

On a single LAN, a MAC-only **Off** override covers additional IPv4 addresses learned for the same device, except conflicting or reserved addresses. Apply checks the ARP table before adding such an override. If the table cannot be read, retry after discovery recovers or assign a fixed address.

### Geneva without a VPN

Check **Overview** for interception, sources and skipped connections. Discovery requires Split traffic without an explicit rule, IPv4 TCP port 80 or 443, readable HTTP Host or TLS SNI and a fresh matching A answer through PoxUI DNS. Browsers using their own encrypted DNS may bypass that observation.

The five-minute DNS miss rate counts connections without a fresh matching A answer among those eligible for a DNS check. Hidden names, unsupported protocols and protected destinations do not count. A miss can result from client caching and does not prove blocking. With no checks there is no percentage.

The Geneva client connection counter counts established TCP connections since service start, not probes or strategy selections. A slot can be ready before a client returns to the site.

Without VLESS, two direct failures only trigger a limited search if two other sites in distinct IPv4 /24 networks outside the target subnet succeeded directly in the last minute. An explicit Geneva group falls back to blocking when neither a verified strategy nor a VPN is available. The first unruled connection can fail before detection.

## 5. Configure DNS and interception

In **Settings → DNS**, add up to 64 local IPv4 records. Enter `printer.home.test` or `*.home.test` and a unicast address such as `192.0.2.10`, then **Apply**. Editing these records requires primary LAN access or a token. Exact names win, then the longest matching wildcard. A wildcard covers all descendants, not the suffix itself. Names must be unique after case and IDNA normalization. Local records are excluded from Geneva diagnostics.

Under **Settings**, configure:

- DNS upstream addresses, including UDP, TCP, DoH and DoT;
- a Direct or VLESS DNS route;
- compatible REDIRECT or TPROXY interception;
- panel authentication/listen settings and other available basic fields.

Routing DNS through VLESS requires DoH or DoT. Configure bootstrap addresses for named resolvers and any explicit Direct fallback in YAML. Without Direct fallback, a tunnel DNS failure does not retry through Direct. A Direct fallback concerns DNS only.

Choose **Apply** once after reviewing the complete draft. Validation errors identify the affected field. **Discard** restores the saved draft; a failed Apply leaves the draft available for correction.

### OpenWrt: https-dns-proxy with Force DNS

Leave **Force DNS** enabled. At startup the native fw4 service detects `/etc/config/https-dns-proxy`. PoxUI intercepts ordinary LAN IPv4 DNS (UDP and TCP port 53) before fw4. It does not change UCI, dnsmasq, its cache or the proxy. Restart PoxUI after installing or removing the proxy package.

The DNS route and upstreams in **Settings → DNS** still apply. With the default system resolver, dnsmasq forwards to the proxy if configured by the package. If you already use **Direct** and `udp://127.0.0.1:5053`, keep that setting if the proxy listens there. Do not point dnsmasq back at PoxUI when PoxUI uses dnsmasq.

Check `nft -n list chain ip poxui_dns dns` before and after a new client lookup. The `POXUI_DNS` iptables counters can stay at zero. Exempt sources retain the router's DNS policy; a dedicated OpenWrt scope keeps its own listener. The hook does not capture IPv6, browser DoH or router-originated queries. On normal stop, PoxUI removes its hook and fw4 handles new queries again.

## 6. Verify from a client

Use a participating test device:

1. Resolve a test name over UDP and TCP.
2. Open an HTTP test endpoint.
3. Download a bounded HTTPS response with normal certificate validation.
4. When TPROXY is enabled, verify UDP separately.
5. Confirm a Direct group bypasses VLESS and a Block group rejects its test destination.

A successful panel response, DNS lookup or HTTP probe alone is not proof of the other paths.

## Backup, update and recovery { #yaml-backups }

The daemon preserves the previous configuration snapshot. Keep additional private off-router copies of the configuration, token, binary and service controller. The panel does not provide YAML import/export, release installation or diagnostic archives.

Use `tools/bootstrap.sh` from the command line for installation, update and rollback. See [Updates and recovery](getting-started.md#updates-and-recovery) and [Troubleshooting](troubleshooting.md).
