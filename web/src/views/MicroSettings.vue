<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NInputNumber, NSelect, NSwitch, useMessage } from 'naive-ui'
import { api } from '../api'
import { disableGeoSource, enableAutoGeo, geoDigest, geoMode, geoSources, importGeo, type GeoSource } from '../geoDraft'
import SplitSetup from '../components/SplitSetup.vue'
import { store, genevaConflict, selectableConnections } from '../store'

const { t, locale } = useI18n()
const message = useMessage()
const cfg = computed(() => store.state.config!)
const geoUploading = reactive({ site: false, ip: false })
const geoUpdate = (source: GeoSource) => store.state.status?.geo_updates?.[source]
const digestFor = (source: GeoSource) => geoDigest(cfg.value, source, store.state.status)
function geoState(source: GeoSource) {
  const mode = geoMode(cfg.value, source)
  if (mode === 'off') return t('conn.off')
  if (mode === 'manual') return t('settings.geoManual')
  const update = geoUpdate(source)
  if (!update) return t('settings.geoAuto')
  if (update.checking) return t('settings.geoChecking')
  const time = new Date(update.next).toLocaleString(locale.value, { dateStyle: 'short', timeStyle: 'short' })
  if (update.failed) return t(digestFor(source) ? 'settings.geoRetry' : 'settings.geoUnavailable', { time })
  return t('settings.geoNext', { time })
}
// The DNS tunnel route selects a routing connection; direct/block are not
// eligible here (the model rejects them).
const dnsConnectionOptions = computed(() => selectableConnections(cfg.value.dns.connection))

const dnsRouteOptions = computed(() => [
  { label: t('settings.legacyDNS'), value: '' },
  { label: t('features.dnsDirect'), value: 'direct' },
  { label: t('features.dnsTunnel'), value: 'connection' },
])
const interceptOptions = [
  { label: 'REDIRECT', value: 'redirect' },
  { label: 'TPROXY', value: 'tproxy' },
]
const processOptions = computed(() => [
  { label: t('settings.genevaProcesses1'), value: 1 },
  { label: t('settings.genevaProcesses2'), value: 2 },
  { label: t('settings.genevaProcesses3'), value: 3 },
])
const workerOptions = computed(() => [
  { label: t('settings.genevaWorkers1'), value: 1 },
  { label: t('settings.genevaWorkers2'), value: 2 },
])
const geneva = computed(() => cfg.value.geneva)

function setGenevaEnabled(on: boolean) {
  cfg.value.geneva = { ...(cfg.value.geneva ?? { enabled: false }), enabled: on }
}

function setGenevaProcesses(processes: number) {
  cfg.value.geneva = { ...(cfg.value.geneva ?? { enabled: false }), processes }
}

function setGenevaWorkers(workers: number) {
  cfg.value.geneva = { ...(cfg.value.geneva ?? { enabled: false }), workers }
}

function commitGenevaNumber(field: 'timeout_seconds' | 'cooldown_minutes', n: number | null) {
  if (geneva.value && n !== null && Number.isInteger(n)) geneva.value[field] = n
}

function commitUpstreams(value: string) {
  cfg.value.dns.upstreams = value.split(/\r\n?|\n/).map((s) => s.trim()).filter(Boolean)
}

function setDnsRoute(route: '' | 'direct' | 'connection') {
  cfg.value.dns.route = route
  // A direct route must not keep a stale connection target.
  if (route !== 'connection') cfg.value.dns.connection = undefined
}

// Manual records live in the shared draft; the backend rejects invalid input on Apply.
const MAX_RECORDS = 64
function addRecord() {
  if ((cfg.value.dns.records?.length ?? 0) >= MAX_RECORDS) return
  const dns = cfg.value.dns
  dns.records ??= []
  dns.records.push({ name: '', ip: '' })
}
function removeRecord(index: number) {
  const records = cfg.value.dns.records!
  records.splice(index, 1)
  if (!records.length) delete cfg.value.dns.records
}
async function importGeoSnapshot(source: 'site' | 'ip', event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  const draft = cfg.value
  geoUploading[source] = true
  try {
    const { digest } = await api.uploadGeoSnapshot(source, file)
    if (cfg.value !== draft) return
    importGeo(draft, source, digest)
    message.success(t('settings.geoImported'))
  } catch (error) {
    message.error(String(error))
  } finally {
    geoUploading[source] = false
    input.value = ''
  }
}

function disableGeo(source: 'site' | 'ip') {
  const removed = disableGeoSource(cfg.value, source)
  message.warning(t('settings.geoDisabledWarning', { count: removed }))
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.settings') }}</h1>
    <section v-if="!cfg.api.no_token_from?.length" class="block">
      <div class="row">
        <label>{{ t('settings.requireToken') }}</label>
        <NSwitch :value="!!cfg.api.require_token" @update:value="(v: boolean) => cfg.api.require_token = v" />
      </div>
      <p class="hint">{{ t('settings.tokenHint') }}</p>
    </section>

    <section class="block">
      <h2>{{ t('settings.geoTitle') }}</h2>
      <p class="hint">{{ t('settings.geoHint') }}</p>
      <div v-for="source in geoSources" :key="source" class="catalog">
        <div class="row">
          <strong>{{ source === 'site' ? 'GeoSite · V2Fly' : 'GeoIP · ip-location-db' }}</strong>
          <NButton v-if="geoMode(cfg, source) !== 'auto'" size="small" :disabled="geoUploading[source]" @click="enableAutoGeo(cfg, source)">{{ t('settings.geoEnable') }}</NButton>
          <NButton v-if="geoMode(cfg, source) !== 'off'" size="small" :disabled="geoUploading[source]" @click="disableGeo(source)">{{ t('settings.geoDisable') }}</NButton>
        </div>
        <p :class="geoUpdate(source)?.failed && geoMode(cfg, source) === 'auto' ? 'warning' : 'hint'">{{ geoState(source) }}</p>
        <details>
          <summary>{{ t('settings.geoAdvanced') }}</summary>
          <div v-if="digestFor(source)" class="digest">SHA-256: {{ digestFor(source) }}</div>
          <label :for="`geo-${source}`">{{ t(source === 'site' ? 'settings.geoSite' : 'settings.geoIP') }}</label>
          <input :id="`geo-${source}`" type="file" :disabled="geoUploading[source]" @change="importGeoSnapshot(source, $event)" />
        </details>
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.routerNet') }}</h2>
      <div class="row">
        <label>{{ t('settings.lan') }}</label>
        <NInput v-model:value="cfg.lan.interface" />
      </div>
      <div class="row">
        <label>{{ t('settings.wan') }}</label>
        <NInput v-model:value="cfg.lan.wan" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.dnsServers') }}</h2>
      <div class="row">
        <label>{{ t('settings.dnsListen') }}</label>
        <NInput v-model:value="cfg.dns.listen" />
      </div>
      <div class="row">
        <label>{{ t('settings.upstreams') }}</label>
        <NInput
          :value="cfg.dns.upstreams.join('\n')"
          type="textarea"
          :autosize="{ minRows: 2 }"
          @update:value="commitUpstreams"
        />
      </div>
      <div class="row">
        <label>{{ t('settings.dnsRouteTitle') }}</label>
        <NSelect :value="cfg.dns.route ?? ''" :options="dnsRouteOptions" @update:value="setDnsRoute" />
      </div>
      <div v-if="cfg.dns.route === 'connection'" class="row">
        <label>{{ t('nav.connections') }}</label>
        <NSelect v-model:value="cfg.dns.connection" :options="dnsConnectionOptions" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.dnsRecordsTitle') }}</h2>
      <p class="hint">{{ t('settings.dnsRecordsHint') }}</p>
      <div
        v-for="(record, index) in cfg.dns.records"
        :key="index"
        class="row dns-record"
      >
        <NInput v-model:value="record.name" :input-props="{ 'aria-label': `${t('settings.dnsRecordNameLabel')} ${index + 1}` }" :placeholder="t('settings.dnsRecordName')" />
        <NInput v-model:value="record.ip" :input-props="{ 'aria-label': `${t('settings.dnsRecordIPLabel')} ${index + 1}` }" :placeholder="t('settings.dnsRecordIP')" />
        <NButton tertiary :aria-label="`${t('settings.dnsRecordRemove')} ${index + 1}`" @click="removeRecord(index)">{{ t('settings.dnsRecordRemove') }}</NButton>
      </div>
      <div class="row">
        <NButton :disabled="(cfg.dns.records?.length ?? 0) >= MAX_RECORDS" @click="addRecord">{{ t('settings.dnsRecordAdd') }}</NButton>
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.intercept') }}</h2>
      <div class="row">
        <label>{{ t('settings.intercept') }}</label>
        <NSelect v-model:value="cfg.intercept.mode" :options="interceptOptions" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.genevaTitle') }}</h2>
      <p class="hint">{{ t('settings.genevaHint') }}</p>
      <SplitSetup v-if="geneva?.enabled" />
      <div class="row">
        <label>{{ t('settings.genevaEnabled') }}</label>
        <NSwitch :disabled="genevaConflict()" :value="geneva?.enabled ?? false" @update:value="setGenevaEnabled">
          <template #checked>{{ t('conn.on') }}</template>
          <template #unchecked>{{ t('conn.off') }}</template>
        </NSwitch>
        <span v-if="genevaConflict()">{{ t('settings.genevaConflict') }}</span>
      </div>
      <p v-if="geneva" class="hint">{{ t('settings.genevaDisabledNote') }}</p>
      <template v-if="geneva">
        <div class="row">
          <label>{{ t('settings.genevaProcesses') }}</label>
          <NSelect :value="geneva.processes ?? 2" :options="processOptions" @update:value="setGenevaProcesses" />
        </div>
        <div class="row">
          <label>{{ t('settings.genevaWorkers') }}</label>
          <NSelect :value="geneva.workers ?? 1" :options="workerOptions" @update:value="setGenevaWorkers" />
        </div>
        <div class="row">
          <label>{{ t('settings.genevaTimeout') }}</label>
          <NInputNumber :value="geneva.timeout_seconds ?? 30" :min="5" :max="60" :precision="0"
            @update:value="(v) => commitGenevaNumber('timeout_seconds', v)" />
        </div>
        <div class="row">
          <label>{{ t('settings.genevaCooldown') }}</label>
          <NInputNumber :value="geneva.cooldown_minutes ?? 60" :min="5" :max="1440" :precision="0"
            @update:value="(v) => commitGenevaNumber('cooldown_minutes', v)" />
        </div>
      </template>
    </section>

    <section class="block">
      <h2>{{ t('settings.panel') }}</h2>
      <div class="row">
        <label>{{ t('settings.panelListen') }}</label>
        <NInput v-model:value="cfg.api.listen" />
      </div>
      <div class="row">
        <label>{{ t('settings.tokenFile') }}</label>
        <NInput v-model:value="cfg.api.token_file" />
      </div>
    </section>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:680px}
.block{margin-top:20px}
h2{font-size:16px;margin-bottom:10px}
.row{display:flex;align-items:center;gap:12px;margin-top:8px}
.row label{width:180px;color:var(--muted);font-size:13px}
.dns-record .n-button{flex:none}
@media (max-width: 550px) {
  .dns-record{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:6px;margin:12px 0}
  .dns-record .n-button{grid-column:2;grid-row:1/3}
}
.catalog{border-top:1px solid var(--line);padding:6px 0 12px}
.catalog .row{flex-wrap:wrap}
.catalog strong{margin-right:auto}
.catalog p,.catalog details{font-size:13px;margin:6px 0}
.catalog input{display:block;max-width:100%;margin-top:5px}
.catalog summary{color:var(--accent);cursor:pointer}
.warning{color:var(--warn)}
.digest{font:12px monospace;overflow-wrap:anywhere;margin:8px 0}
.hint{color:var(--muted)}
.row :deep(.n-input),.row :deep(.n-select){flex:1;min-width:0}
</style>
