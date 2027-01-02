// Wire types for the Micro panel. Configuration includes legacy fields so drafts preserve saved data.

// Routing policy; an empty value inherits the enclosing/default policy.
export type Mode = '' | 'split' | 'full' | 'off'

// Kernel interception mechanism selected by the backend.
export type InterceptMode = 'redirect' | 'tproxy'

// Selects which protocol-specific connection payload is populated.
export type ConnType = 'wireguard' | 'amneziawg' | 'link' | 'singbox'

// Single WireGuard peer, including optional route and keepalive settings.
export interface WGPeer {
  endpoint: string
  public_key: string
  preshared_key?: string
  allowed_ips?: string[]
  keepalive?: number
}

// WireGuard interface credentials and its single peer.
export interface WireGuard {
  private_key: string
  address: string[]
  mtu?: number
  peer: WGPeer
}

// Named routing target with protocol payload and optional fallback.
export interface Connection {
  id: string
  name: string
  type: ConnType
  // Administrative state; saved profiles and fallback references are retained.
  disabled?: boolean
  wireguard?: WireGuard
  // Complete single-peer AWG .conf; contains secrets and is parsed server-side.
  amneziawg?: string
  link?: string
  outbound?: Record<string, unknown>
  endpoint?: Record<string, unknown>
  // Standalone native tunnel or router-interface connection ID used to reach this server, not a fallback.
  detour?: string
  // Immediate fallback: another connection ID or direct.
  fallback?: string
  // Owner subscription ID; member connections are managed on the Subscriptions screen.
  subscription?: string
}

// Subscription selection mode: best-latency automatic or a fixed manual server.
export type SubscriptionMode = 'auto' | 'manual'

// Remote server feed materialized into connections carrying Connection.subscription.
export interface Subscription {
  id: string
  name: string
  url: string
  send_hwid?: boolean
  disabled?: boolean
  mode: SubscriptionMode
  // Member connection ID used in manual mode.
  selected?: string
  // Manual selection was lost; no member is selected until the operator picks one.
  selection_required?: boolean
  auto_update: boolean
  // Periodic refresh cadence in seconds; the backend defaults unset values.
  refresh_interval?: number
}

// Route group with one selector family: domain/address rules, GeoSite, GeoIP, or UDP ports.
export interface Group {
 disabled?: boolean
 preset?: { id:string; version:string; base:string[]; auto_update:boolean }
  name: string
  target: string
  ndms_profiles?: string[]
  entries: string[]
  fake_ip?: boolean
  native_rule_sets?: string[]
  udp_ports?: string[]
  countries?: string[]
  geosite_tags?: string[]
  // Labels from category databases, such as RU-BLOCKED; combined with countries.
  categories?: string[]
  except?: boolean
  // Value-based exclusions preserve entries, selector order and preset membership.
  disabled_entries?: string[]
  disabled_countries?: string[]
  disabled_categories?: string[]
}

// Binary rule-set metadata in the shared configuration. File sources omit url.
export interface NativeRuleSet {
  geosite_tags?: string
  id: string
  name: string
  digest: string
  url?: string
}

// A user-owned list that has no routing effect until copied into a group.
export interface LocalPreset {
  id: string
  name: string
  entries: string[]
  disabled_entries?: string[]
}

// Subnet-level default routing policy for matching devices.
export interface Network {
  name: string
  cidr: string
  mode: Mode
  target?: string
}

// MAC-based routing override, optionally tied to a configured IP.
export interface Client {
  name: string
  mac: string
  ip?: string
  mode?: Mode
  target?: string
}

// Without all_groups, only rule groups that reference id are used.
export interface NdmsProfile {
  id: string
  all_groups?: boolean
}

// Source of a discovered device's effective routing. "ndms" is a projected
// Split/Off policy from the accepted NDMS overlay; an explicit device mode or
// target is "manual" and wins over the overlay, while a name or pinned address
// alone does not.
export type RoutingSource = 'ndms' | 'manual' | 'network'

// Optional Geneva settings; presence of the section marks the new format and
// reserves the geneva/vpn-only/direct-only group targets.
export interface GenevaConfig {
  enabled: boolean
  // Geneva run processes, 1–3; 2 by default.
  processes?: number
  // Workers per process, 1–2; 1 by default.
  workers?: number
  // 5–60 seconds per check; 30 by default.
  timeout_seconds?: number
  // 5–1440 minutes of cooldown after a failed attempt; 60 by default.
  cooldown_minutes?: number
}

// Whole configuration exchanged with the API and edited as one shared draft.
export interface Config {
 schema_version?: number
 filters?: {sources: FilterSource[]; exceptions:string[]}
  api: {
    listen: string
    token_file: string
    tls_cert_file?: string
    tls_key_file?: string
    require_token?: boolean
    no_token_from?: string[]
  }
  lan: { interface: string; wan: string; additional_interfaces?: string[] }
  dns: DNSConfig
  intercept: { mode: InterceptMode; tcp_port: number; udp_port: number; fwmark: number; route_table: number }
  openwrt_scope?: {
    ingress: string
    group: string
    dns_listen: string
    dns_upstream: string
    tcp_port: number
    reply_mark: number
  }
  geoip: GeoIPConfig
  micro_geo?: { site?: string; ip?: string; site_mode?: 'auto' | 'off'; ip_mode?: 'auto' | 'off' }
  failover?: { url: string; interval: number; down_after: number; up_after: number }
  connections: Connection[] | null
  subscriptions?: Subscription[] | null
  groups: Group[] | null
  geosite_url?: string
  native_rule_sets?: NativeRuleSet[]
  local_presets?: LocalPreset[]
  networks: Network[] | null
  clients: Client[] | null
  // Legacy single NDMS profile using all rule groups.
  ndms_policy?: string
  ndms_profiles?: NdmsProfile[]
  ndms_inherit_unassigned?: boolean
  // Omitted or null uses the startup Go limit, or the daemon's 768 MiB default.
  system?: { memory_limit_mib?: number | null } | null
  // Absent in older configurations; the backend defaults it when saved.
  geneva?: GenevaConfig
  // Opaque token stamped by the daemon; PUT carries the draft's base token.
  revision?: string
}

// Authentication and trusted-network policy for the requesting address.
export interface Session {
  authed: boolean
  trusted: boolean
  primary_lan?: boolean
  network?: string
  ip: string
}

// Public identity of the executable serving the panel.
export interface BuildIdentity {
  version?: string
  variant: 'micro'
  arch: string
  revision?: string
  dirty?: boolean
}

// One evaluated strategy kept in the history table.
export interface GenevaStrategy {
  id: string
  strategy: string
  domains: number
  successes: number
  failures: number
  // Unix seconds; 0 when never successful.
  last_success: number
  http: boolean
  https: boolean
  rating: number
}

// One verified or probable route currently available for a host:port.
// state tells apart a route proven by a successful probe ('confirmed') from a
// route chosen by a short search ('probable'). path is the route in use: the
// Geneva slot, the VPN peer, the direct path, 'block', or '' while no route is
// selected yet. An empty list means no route is verified.
export interface GenevaRoute {
  host: string
  port: number
  state: 'confirmed' | 'probable'
  path: 'geneva' | 'direct' | 'vpn' | 'block' | ''
}

// Geneva runtime state reported by the daemon (absent in older builds).
export interface GenevaStatus {
  state: 'disabled' | 'unavailable' | 'idle' | 'checking' | 'searching' | 'paused' | 'cooldown'
  reason: 'none' | 'platform' | 'binary' | 'firewall' | 'memory' | 'cpu' | 'budget' | 'timeout' | 'failed' | 'capacity' | 'stopped'
  processes: number
  // Processes actually used after the capability cap.
  effective_processes: number
  workers: number
  effective_workers: number
  active_searches: number
  jobs: { host: string; port: number; state: 'checking' | 'searching'; workers: number }[]
  // Active confirmed and probable routes, newest first; the first entry is the
  // last route the client selected after detection, fallback included.
  routes: GenevaRoute[]
  // Confirmed reuse from a live slot or saved history.
  reused: number
  strategies: GenevaStrategy[]
  queued: number
  active_slots: number
  retry_after_seconds: number
  child_rss_bytes: number
  decisions: { vpn: number; block: number; direct: number; geneva: number }
  observed: number
  skipped: { unsupported: number; name: number; dns: number; protected: number }
  rejected: number
  // Keys currently in each detection state.
  detection: { suspected: number; reachable: number; confirmed: number; probable: number; inconclusive: number }
  // Time left for the current diagnostic or search, while one runs.
  remaining_seconds?: number
  // Cumulative successful client TCP connections that reached the site
  // through Geneva. Not a check count and not an HTTP success count.
  connected?: number
  // Samples of the rolling 300 s window that checked admission: connections
  // that were eligible plus connections skipped for a missing DNS answer.
  // checked counts the whole window, missing only those without a DNS answer.
  // Absent on daemons without the window.
  dns_window?: { checked: number; missing: number }
}

// Applied daemon state, runtime capabilities, and connection observations.
export interface Status {
  geo_updates?: Partial<Record<'site' | 'ip', { digest?: string; checking: boolean; failed: boolean; next: string }>>
  build?: BuildIdentity
  started: string
  mode: string
  sources: number
  connections: number
  groups: number
  entries: number
  clients: number
  online_devices: number
  dns: string
  firewall: boolean
  openwrt_scope?: 'active' | 'guarded' | 'unavailable'
  restored: number
  config_revision?: string
  // A live configuration whose YAML write failed is being retried; a restart
  // before it succeeds would restore older state.
  save_pending?: boolean
  save_durability_uncertain?: boolean
  config_migration_pending?: boolean
  geneva?: GenevaStatus
}

// Discovered LAN device and its resolved client/routing identity.
export interface Device {
  mac: string
  // Discovered address; empty for a binding_unresolved MAC.
  ip: string
  client?: string
  mode?: Mode
  hostname?: string
  hostname_source?: 'dhcp' | 'dns'
  // Different MACs were observed at this address in multi-LAN mode, so the
  // compiler ignores a positive learned-MAC policy here.
  address_conflict?: boolean
  // This MAC was observed at more than one IPv4 address in multi-LAN mode.
  // The row has no single address; the compiler ignores a positive learned-MAC
  // policy, while a static IP or Off policy stays active.
  binding_unresolved?: boolean
  // Source of the effective routing above; omitted by older daemons.
  routing_source?: RoutingSource
  // False for a record synthesized for a configured MAC without a neighbor
  // entry: it resolves the applied policy but is not a discovery result.
  // Absent means the row came from discovery.
  online?: boolean
}

// Display metadata returned by the server-side connection-link parser.
export interface LinkPreview {
  type: ConnType
  name: string
  protocol: string
  server: string
  port?: number
  tls?: boolean
  transport: string
  addresses?: string[]
}

// One traffic-history sample; t is an epoch timestamp in milliseconds.
export interface StatPoint {
  t: number
  unique: number
  down: number
  up: number
}

// Per-host traffic totals and last activity reported by the backend.
export interface HostStat {
  host: string
  down: number
  up: number
  requests: number
  last_seen: number
}

// Current rates, cumulative traffic, and optional history for one outbound tag.
export interface OutboundStats {
  tag: string
  active: number
  unique: number
  down: number
  up: number
  down_total: number
  up_total: number
  peak_down: number
  peak_unique: number
  series: StatPoint[] | null
  top: HostStat[] | null
}

// Outbound traffic and process resource usage captured by the daemon.
export interface StatsSnapshot {
  outbounds: OutboundStats[] | null
  system: { cpu: number; mem_pct: number; mem_mb: number; process?: { cpu?: number; rss_bytes: number } }
}

// Manual local DNS answer: an exact name or "*.suffix" answered with a fixed IPv4.
export interface DnsRecord { name: string; ip: string }

// Resolver endpoints, routing and interception policy, bootstrap addresses, and blocking options.
export interface DNSConfig {listen:string;upstreams:string[];fallback:string;route?:''|'direct'|'connection';connection?:string;failure?:''|'strict'|'direct';bootstrap?:Record<string,string>;client_ip_upstream?:string;block_encrypted?:boolean;firefox_canary?:boolean;bypass_sources?:string[];records?:DnsRecord[]}

// Configured downloadable blocklist and its update policy.
export interface FilterSource {id:string;name:string;url:string;enabled:boolean;auto_update:boolean}

// Country database entry: a built-in referenced by ID, or a custom HTTPS URL or local MMDB.
// List order is lookup priority; the first enabled database that knows an address wins.
// kind 'category' marks a custom database of labels used by group categories.
export interface GeoIPDatabase { id: string; name?: string; url?: string; file?: string; kind?: 'category'; enabled: boolean }

// Country databases; url and file are legacy single-database fields migrated by the backend.
// download_via selects a standalone connection; omission and "direct" keep direct downloads.
export interface GeoIPConfig { databases: GeoIPDatabase[]; download_via?: string; url?: string; file?: string }
