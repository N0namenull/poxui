import type { Config, Group, Status } from './types'

export type GeoSource = 'site' | 'ip'
export const geoSources: GeoSource[] = ['site', 'ip']
const modeKey = (source: GeoSource) => source === 'site' ? 'site_mode' : 'ip_mode'

export function geoMode(config: Config, source: GeoSource) {
  const geo = config.micro_geo
  return geo?.[modeKey(source)] ?? (geo?.[source] ? 'manual' : 'auto')
}

// An unused automatic catalog comes from status, not from a draft mutation.
export function geoDigest(config: Config, source: GeoSource, status?: Status | null) {
  if (geoMode(config, source) === 'off') return
  return config.micro_geo?.[source] || status?.geo_updates?.[source]?.digest
}

export function enableAutoGeo(config: Config, source: GeoSource) {
  config.micro_geo ??= {}
  config.micro_geo[modeKey(source)] = 'auto'
}

export function importGeo(config: Config, source: GeoSource, digest: string) {
  config.micro_geo ??= {}
  config.micro_geo[source] = digest
  delete config.micro_geo[modeKey(source)]
}

// Pin precisely the revision from which the user chose a tag or country.
export function selectGeo(config: Config, group: Group, source: GeoSource, values: string[], digest: string) {
  if (values.length && !config.micro_geo?.[source]) {
    enableAutoGeo(config, source)
    config.micro_geo![source] = digest
  }
  setGeoSelectors(group, source, values)
}

// Apply expands a country only once, even if several groups need it.
export function countryBudget(groups: Group[], counts: Record<string, number>, limit: number) {
  const selected = new Set<string>()
  let used = 0
  for (const group of groups) {
    if (group.disabled) continue
    for (const cc of group.countries ?? []) {
      if (selected.has(cc)) continue
      used += counts[cc] ?? 0
      selected.add(cc)
    }
  }
  return { used, limit, exceeds: (cc: string) => !selected.has(cc) && used + counts[cc] > limit }
}

// Removing a snapshot from the draft must also remove selectors that need its data.
export function disableGeoSource(config: Config, source: GeoSource): number {
  config.micro_geo ??= {}
  config.micro_geo[modeKey(source)] = 'off'
  delete config.micro_geo[source]
  let removed = 0
  for (const group of config.groups ?? []) {
    if (source === 'site' && group.geosite_tags?.length) {
      removed += group.geosite_tags.length
      delete group.geosite_tags
    }
    if (source === 'ip' && group.countries?.length) {
      removed += group.countries.length
      delete group.countries
    }
  }
  return removed
}

export function setGeoSelectors(group: Group, source: GeoSource, values: string[]): void {
  if (values.length) {
    group.entries = []
    delete group.udp_ports
    if (source === 'site') delete group.countries
    else delete group.geosite_tags
  }
  if (source === 'site') {
    if (values.length) group.geosite_tags = values
    else delete group.geosite_tags
  } else {
    if (values.length) group.countries = values
    else delete group.countries
  }
}
