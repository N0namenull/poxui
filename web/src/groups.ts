import type { Group } from './types'

// Session identity deliberately stays out of the persisted configuration.
const keys = new WeakMap<Group, string>()
let nextKey = 0
// Keep selection stable across renames without persisting UI identity.
export function groupKey(group: Group): string {
  let key = keys.get(group)
  if (!key) {
    key = `group-${++nextKey}`
    keys.set(group, key)
  }
  return key
}

export function isUdpPortGroup(group: Group): group is Group & { udp_ports: [string, ...string[]] } {
  return !!group.udp_ports?.length
}

// Domain-only targets reserved by the Geneva section; they exist only when the
// config carries it, mirroring the backend's reservation.
export const GENEVA_TARGETS = ['geneva', 'vpn-only', 'direct-only'] as const

export function hasGenevaSection(config: { geneva?: unknown } | null | undefined): boolean {
  return !!config?.geneva
}

// The geneva target routes through Geneva checks with a VPN/block fallback;
// the other two are strict path exceptions.
export function isGenevaTarget(target: string): boolean {
  return target === 'geneva'
}

export function isStrictTarget(target: string): boolean {
  return target === 'vpn-only' || target === 'direct-only'
}

// Match the backend's ASCII decimal bounds and Unicode whitespace handling.
export function validUdpPort(value: unknown): boolean {
  if (typeof value !== 'string') return false
  const match = /^\p{White_Space}*([0-9]+)(?:\p{White_Space}*-\p{White_Space}*([0-9]+))?\p{White_Space}*$/u.exec(value)
  if (!match) return false
  const first = Number(match[1])
  const last = Number(match[2] ?? match[1])
  return first >= 1 && first <= last && last <= 65535 &&
    !(first <= 53 && last >= 53) && !(first <= 443 && last >= 443)
}

// Blank lines separate values, but saving an empty list would change the group type.
export function udpPortsFromText(text: string): string[] | null {
  const ports = text.split(/\r\n?|\n/).map(line => line.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '')).filter(Boolean)
  return ports.length && ports.every(validUdpPort) ? ports : null
}

