import { test } from 'node:test'
import assert from 'node:assert/strict'
import { countryBudget, disableGeoSource, enableAutoGeo, geoDigest, geoMode, importGeo, selectGeo, setGeoSelectors } from '../src/geoDraft.ts'
import { addServices, serviceGroup } from '../src/services.ts'
import type { Config, Group, Status } from '../src/types.ts'

test('combined country budget counts enabled countries once and leaves selected values removable', () => {
  const group = config().groups![0]
  const budget = countryBudget([group, { ...group }, { ...group, countries: ['DE'], disabled: true }], { US: 6, DE: 5, IS: 4 }, 10)
  assert.equal(budget.used, 6)
  assert.equal(budget.exceeds('US'), false)
  assert.equal(budget.exceeds('DE'), true)
  assert.equal(budget.exceeds('IS'), false)
})

function config(): Config {
  return {
    micro_geo: { site: 'site-digest', ip: 'ip-digest' },
    groups: [{ name: 'rules', target: 'direct', entries: ['example.test'], geosite_tags: ['category-a'], countries: ['US'] }],
  } as Config
}

test('Quick routing adds editable domains and Telegram networks to the selected tunnel without overwriting existing rules', () => {
  const groups: Group[] = []
  assert.ok(addServices(groups, ['YouTube', 'Telegram', 'AI'], 'vpn1', id => id))
  assert.ok(groups.every(g => g.target === 'vpn1'))
  assert.ok(groups[0].entries.includes('googlevideo.com'))
  assert.ok(groups[1].entries.includes('t.me') && groups[1].entries.includes('149.154.160.0/20'))
  assert.ok(groups[2].entries.includes('chatgpt.com') && groups[2].entries.includes('claude.ai'))
  groups[1].disabled = true
  assert.equal(addServices(groups, ['Telegram'], 'direct', id => id), false)
  assert.equal(groups[1].target, 'vpn1')
  groups[1].entries.length = 0
  assert.equal(serviceGroup(groups, 'Telegram'), undefined)
  const full = Array<Group>(15).fill(groups[0])
  assert.equal(addServices(full, ['Telegram', 'AI'], 'vpn1', id => id), false)
  assert.equal(full.length, 15)
})

test('Geo selectors store choices and omit empty selector fields', () => {
  const group: Group = { name: 'rules', target: 'direct', entries: [] }
  setGeoSelectors(group, 'site', ['category-a', 'category-b'])
  assert.deepEqual(group.geosite_tags, ['category-a', 'category-b'])
  setGeoSelectors(group, 'site', [])
  assert.equal('geosite_tags' in group, false)
})

test('disabling one Geo source clears only its digest and dependent draft selectors', () => {
  const draft = config()
  assert.equal(disableGeoSource(draft, 'site'), 1)
  assert.equal(geoMode(draft, 'site'), 'off')
  assert.equal(geoDigest(draft, 'ip'), 'ip-digest')
  assert.equal('geosite_tags' in draft.groups![0], false)
  assert.deepEqual(draft.groups![0].countries, ['US'])
  assert.deepEqual(draft.groups![0].entries, ['example.test'])
  assert.equal(disableGeoSource(draft, 'ip'), 1)
  assert.equal(geoMode(draft, 'ip'), 'off')
  assert.equal('countries' in draft.groups![0], false)
})

test('reading an automatic list does not dirty the draft; a selection pins its exact revision', () => {
  const draft = config()
  delete draft.micro_geo
  const status = { geo_updates: { site: { digest: 'first' } } } as Status
  const digest = geoDigest(draft, 'site', status)!
  assert.equal(digest, 'first')
  assert.equal(draft.micro_geo, undefined)
  selectGeo(draft, draft.groups![0], 'site', ['video'], digest)
  status.geo_updates!.site!.digest = 'second'
  assert.equal(geoDigest(draft, 'site', status), 'first')
  assert.equal(geoMode(draft, 'site'), 'auto')
  importGeo(draft, 'site', 'custom')
  assert.equal(geoMode(draft, 'site'), 'manual')
  enableAutoGeo(draft, 'site')
  assert.equal(geoDigest(draft, 'site', status), 'custom')
  assert.deepEqual(draft.groups![0].geosite_tags, ['video'])
  disableGeoSource(draft, 'site')
  assert.equal(geoDigest(draft, 'site', status), undefined)
})
