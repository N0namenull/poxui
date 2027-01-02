<script setup lang="ts">
import { computed, nextTick, reactive, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, NSwitch, useMessage } from 'naive-ui'
import { Check, Plus, Trash2 } from '@lucide/vue'
import { api } from '../api'
import { store, genevaConflict, groupTargetOptions, selectableTargets, targetLabel } from '../store'
import { groupKey, isGenevaTarget, isStrictTarget, udpPortsFromText } from '../groups'
import { countryBudget, geoDigest, geoSources, selectGeo, type GeoSource } from '../geoDraft'
import { addServices, serviceGroup, serviceNames, type Service } from '../services'
import SplitSetup from '../components/SplitSetup.vue'
import type { Group } from '../types'

const { t, locale } = useI18n()
const message = useMessage()
const cfg = computed(() => store.state.config!)
const groups = computed(() => cfg.value.groups ?? [])
const selected = ref<Service[]>([])
const activeVPN = computed(() => cfg.value.connections?.find(c => !c.disabled))
const target = ref<string | null>(null)
const options = computed(() => selectableTargets())
watch(activeVPN, vpn => { target.value = vpn?.id ?? null }, { immediate: true })
const label = (id: Service) => id === 'AI' ? t('groups.ai') : id
const cards = computed(() => serviceNames.map(id => ({ id, existing: serviceGroup(groups.value, id) })))
function toggleService(id: Service) {
  const i = selected.value.indexOf(id)
  if (i < 0) selected.value.push(id)
  else selected.value.splice(i, 1)
}
function addSelected() {
  if (!target.value) return
  if (!addServices(groups.value, selected.value, target.value, label)) return message.error(t('groups.limit'))
  selected.value = []
}

const digestFor = (source: GeoSource) => geoDigest(cfg.value, source, store.state.status)
// One read per snapshot, shared across every group. Ignore replies from a discarded draft.
function catalog(source: GeoSource) {
  const data = shallowRef<Awaited<ReturnType<typeof api.geoCatalog>>>()
  const loading = ref(false)
  const failed = ref(false)
  watch(() => digestFor(source), async (digest, _, onCleanup) => {
    data.value = undefined
    failed.value = false
    loading.value = !!digest
    if (!digest) return
    let current = true
    onCleanup(() => { current = false })
    try {
      const result = await api.geoCatalog(source, digest)
      if (current) data.value = result
    } catch {
      if (current) failed.value = true
    } finally {
      if (current) loading.value = false
    }
  }, { immediate: true })
  const budget = computed(() => {
    const db = data.value
    if (db?.prefixes && db.limit) return countryBudget(groups.value, db.prefixes, db.limit)
  })
  const choices = computed(() => {
    const db = data.value
    if (!db) return []
    if (source === 'site') return db.values.map(value => ({ value, label: value }))
    const names = new Intl.DisplayNames([locale.value], { type: 'region' })
    return db.values.map(value => ({
      value, label: `${names.of(value)} · ${value} (${db.prefixes?.[value]})`,
      disabled: budget.value?.exceeds(value),
    }))
  })
  return reactive({ choices, budget, loading, failed })
}
const catalogs = { site: catalog('site'), ip: catalog('ip') }
const geoLabel = (source: GeoSource) => t(source === 'site' ? 'groups.geoSite' : 'groups.geoCountries')
const geoValues = (g: Group, source: GeoSource) => (source === 'site' ? g.geosite_tags : g.countries) ?? []
const geoType = (g: Group) => g.geosite_tags?.length ? 'site' : g.countries?.length ? 'ip' : undefined
const entryText = reactive(new WeakMap<Group, string>())
const udpText = reactive(new WeakMap<Group, { text: string; original?: string[] }>())
const expanded = new WeakSet<Group>()
function domainOnly(g: Group) {
  return !!cfg.value.geneva && (isGenevaTarget(g.target) || isStrictTarget(g.target))
}
function commitGeo(g: Group, source: GeoSource, values: string[]) {
  const used = groups.value.reduce((n, other) => n + (g === other ? 0 : geoValues(other, source).length), 0)
  if (used + values.length > 8) return message.error(t('groups.geoLimit'))
  const digest = digestFor(source)
  if (!digest || catalogs[source].loading) return
  selectGeo(cfg.value, g, source, values, digest)
  if (values.length && !g.name.trim()) g.name = geoLabel(source)
}
const page = ref<HTMLElement>()
async function addGroup() {
  groups.value.push({ name: '', target: target.value ?? 'direct', entries: [] })
  expanded.add(groups.value[groups.value.length - 1])
  await nextTick()
  page.value?.querySelector<HTMLInputElement>('section:last-of-type .name input')?.focus()
}
function removeGroup(g: Group) {
  cfg.value.groups = groups.value.filter(x => x !== g)
}
function setTarget(g: Group, value: string) {
  if (!genevaConflict() && (isGenevaTarget(value) || isStrictTarget(value))) {
    if (g.udp_ports?.length || geoType(g) || g.entries.some(v => v.includes('/') || v.includes(':') || /^\d+(?:\.\d+){3}$/.test(v))) {
      message.error(t('groups.udpDisabledForGeneva'))
      return
    }
    cfg.value.geneva ??= { enabled: false }
  }
  g.target = value
}
function commitEntries(g: Group, value: string) {
  entryText.set(g, value)
  g.entries = value.split(/\r\n?|\n/).map(s => s.trim()).filter(Boolean)
}
function editUDP(g: Group, value: string) {
  const draft = udpText.get(g)
  const original = draft ? draft.original : g.udp_ports
  udpText.set(g, { text: value, original })
  const ports = value.trim() ? udpPortsFromText(value) ?? original : undefined
  if (ports) g.udp_ports = ports
  else delete g.udp_ports
}
function finishUDP(g: Group) {
  const value = udpText.get(g)?.text
  if (value?.trim() && !udpPortsFromText(value)) message.error(t('groups.udpInvalid'))
  udpText.delete(g)
}
</script>

<template>
  <div ref="page" class="page">
    <h1>{{ t('ui.rules') }}</h1>
    <SplitSetup />
    <section class="panel">
      <h2>{{ t('groups.quick') }}</h2>
      <p class="hint">{{ t('groups.quickHint') }}</p>
      <div class="services">
        <button v-for="{ id, existing } in cards" :key="id" type="button" class="service"
          :aria-pressed="!!existing || selected.includes(id)" :disabled="!!existing" @click="toggleService(id)">
          <span>{{ label(id) }}<small v-if="existing">{{ existing.disabled ? t('conn.off') : targetLabel(existing.target) }}</small></span>
          <Check v-if="existing || selected.includes(id)" :size="17" />
          <Plus v-else :size="17" />
        </button>
      </div>
      <div class="row">
        <NSelect v-model:value="target" :options="options" class="path" :placeholder="t('groups.chooseTarget')" />
        <NButton type="primary" :disabled="!target || !selected.length" @click="addSelected">{{ t('groups.addSelected', { n: selected.length }) }}</NButton>
      </div>
      <p v-if="!activeVPN" class="hint"><RouterLink to="/network/connections">{{ t('groups.addVPN') }}</RouterLink></p>
    </section>
    <div class="row heading">
      <h2>{{ t('groups.list') }} · {{ groups.length }}/16</h2>
      <NButton secondary :disabled="groups.length >= 16" @click="addGroup"><Plus :size="16" />{{ t('groups.group') }}</NButton>
    </div>
    <p v-if="geoSources.some(s => !digestFor(s) || store.state.status?.geo_updates?.[s]?.failed)" class="hint">
      {{ t('groups.geoHint') }} <RouterLink to="/settings">{{ t('settings.geoTitle') }}</RouterLink>
    </p>
    <p class="hint">{{ t('groups.targetPriorityHint') }}</p>
    <section v-for="g in groups" :key="groupKey(g)" class="panel">
      <div class="row">
        <NInput v-model:value="g.name" :placeholder="t('groups.newGroup')" class="name" />
        <NSelect :value="g.target" :options="groupTargetOptions(g.target)" class="target" @update:value="(v: string) => setTarget(g, v)" />
        <NSwitch :value="!g.disabled" @update:value="g.disabled = !g.disabled">
          <template #checked><span class="on">{{ t('conn.on') }}</span></template><template #unchecked>{{ t('conn.off') }}</template>
        </NSwitch>
        <NButton quaternary :aria-label="t('common.delete')" @click="removeGroup(g)"><Trash2 :size="16" /></NButton>
      </div>
      <p v-if="domainOnly(g)" class="hint">{{ t(isGenevaTarget(g.target) ? 'groups.genevaGroupHint' : 'groups.strictTargetHint') }}</p>
      <template v-if="!domainOnly(g) && !g.entries.length && !g.udp_ports?.length">
        <template v-for="source in geoSources" :key="source">
          <div v-if="digestFor(source) && (!geoType(g) || geoType(g) === source)" class="selector">
            <label>{{ geoLabel(source) }}</label>
            <span v-if="source === 'ip' && catalogs.ip.budget" class="hint">{{ t('groups.prefixBudget', { used: catalogs.ip.budget.used, limit: catalogs.ip.budget.limit }) }}</span>
            <NSelect multiple filterable clearable :loading="catalogs[source].loading" :placeholder="t('groups.chooseGeo')"
              :value="geoValues(g, source)" :options="catalogs[source].choices" @update:value="(v: string[]) => commitGeo(g, source, v)" />
            <span v-if="catalogs[source].failed" class="warning">{{ t('groups.geoFailed') }}</span>
            <span v-else-if="!catalogs[source].loading && !catalogs[source].choices.length" class="hint">{{ t('groups.geoEmpty') }}</span>
          </div>
        </template>
      </template>
      <template v-if="!geoType(g)">
        <details :open="expanded.has(g)">
          <summary>{{ t('groups.manual', { n: g.entries.length + (g.udp_ports?.length ?? 0) }) }}</summary>
          <NInput v-if="!g.udp_ports?.length" :value="entryText.get(g) ?? g.entries.join('\n')" type="textarea"
            :placeholder="t(domainOnly(g) ? 'groups.entriesHintDomains' : 'groups.entriesHint')" :autosize="{ minRows: 2, maxRows: 7 }"
            @blur="entryText.delete(g)" @update:value="(v: string) => commitEntries(g, v)" />
          <NInput v-if="!domainOnly(g) && !g.entries.length" :value="udpText.get(g)?.text ?? g.udp_ports?.join('\n') ?? ''" type="textarea"
            :placeholder="t('groups.udpPorts')" :autosize="{ minRows: 2 }" @update:value="(v: string) => editUDP(g, v)" @blur="finishUDP(g)" />
        </details>
      </template>
    </section>
    <p v-if="!groups.length" class="hint">{{ t('groups.noDomainGroups') }}</p>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:820px}
h2{font-size:17px;margin:0}
.hint,summary,small{color:var(--muted);font-size:13px}
.hint{margin:0;line-height:1.55}
.hint+.hint{margin-top:5px}
a{color:var(--accent)}
.on{color:var(--page)}
.warning{color:var(--warn)}
.panel,.selector{display:flex;flex-direction:column;gap:10px;min-width:0}
.panel{padding:16px;margin-top:12px;border:1px solid var(--line);border-radius:12px;background:var(--card)}
.services{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px;margin:4px 0}
.service{display:flex;align-items:center;justify-content:space-between;gap:6px;padding:12px;min-height:48px;color:var(--text);background:var(--page);border:1px solid var(--line);border-radius:9px;cursor:pointer;font:inherit;text-align:left}
.service[aria-pressed=true]:enabled,.service:hover:enabled{color:var(--accent);border-color:var(--accent)}
.service[aria-pressed=true]:enabled{background:var(--sidebar-active)}
.service:disabled{cursor:default;color:var(--muted)}
.service span,small{display:block;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.service svg{flex-shrink:0}
.row{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.heading{justify-content:space-between;margin:26px 0 8px}
.name,.path{flex:1;min-width:0}
.target{width:205px}
summary{cursor:pointer}
details[open] summary{margin-bottom:8px}
.n-input+.n-input{margin-top:8px}
@media(max-width:640px){.services{grid-template-columns:repeat(2,minmax(0,1fr))}.name,.path{flex:1 0 100%}.target{flex:1;min-width:0}.panel{padding:12px}.page{padding:8px}.service{padding:9px}}
</style>
