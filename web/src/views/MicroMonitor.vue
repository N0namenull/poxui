<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, useMessage } from 'naive-ui'
import { Server, Layers, Users, ArrowDown, ArrowUp, Globe, ShieldCheck } from '@lucide/vue'
import { store } from '../store'
import { api, ApiError } from '../api'
import { useStats } from '../useStats'
import { mbit } from '../format'
import type { GenevaRoute, GenevaStatus } from '../types'

const { t } = useI18n()
const message = useMessage()
const st = computed(() => store.state.status)
const geneva = computed(() => st.value?.geneva)
const applied = store.applied
const hasVPN = computed(() => applied.value?.connections?.some(c => !c.disabled))
const hasSplit = computed(() => applied.value?.networks?.some(n => n.mode === 'split') ||
  applied.value?.clients?.some(c => c.mode === 'split'))
const genevaOn = computed(() => applied.value?.geneva?.enabled === true)
// Running needs a live slot: idle alone says nothing until a search owns one.
const running = computed(() => genevaOn.value && geneva.value?.state === 'idle' && (geneva.value?.active_slots ?? 0) > 0)
// Micro keeps a bounded live series only; no host history.
const { snap } = useStats(3000, false)

let timer: ReturnType<typeof setInterval> | undefined
async function refresh() {
  try {
    await store.refreshStatus()
  } catch {
    /* The shell handles unauthorized responses. */
  }
}
onMounted(() => {
  void refresh()
  timer = setInterval(refresh, 5000)
})
onUnmounted(() => clearInterval(timer))

const down = computed(() => (snap.value?.outbounds ?? []).reduce((sum, o) => sum + o.down, 0))
const up = computed(() => (snap.value?.outbounds ?? []).reduce((sum, o) => sum + o.up, 0))

const STATE_KEYS: Record<GenevaStatus['state'], string> = {
  disabled: 'monitor.genevaStateDisabled',
  unavailable: 'monitor.genevaStateUnavailable',
  idle: 'monitor.genevaStateIdle',
  checking: 'monitor.genevaStateChecking',
  searching: 'monitor.genevaStateSearching',
  paused: 'monitor.genevaStatePaused',
  cooldown: 'monitor.genevaStateCooldown',
}
const REASON_KEYS: Record<GenevaStatus['reason'], string> = {
  none: 'monitor.genevaReasonNone',
  platform: 'monitor.genevaReasonPlatform',
  binary: 'monitor.genevaReasonBinary',
  firewall: 'monitor.genevaReasonFirewall',
  memory: 'monitor.genevaReasonMemory',
  cpu: 'monitor.genevaReasonCpu',
  budget: 'monitor.genevaReasonBudget',
  timeout: 'monitor.genevaReasonTimeout',
  failed: 'monitor.genevaReasonFailed',
  capacity: 'monitor.genevaReasonCapacity',
  stopped: 'monitor.genevaReasonStopped',
}

function stateLabel(s: GenevaStatus['state']): string {
  return t(STATE_KEYS[s] ?? 'monitor.unknown')
}
function reasonLabel(r: GenevaStatus['reason']): string {
  return t(REASON_KEYS[r] ?? 'monitor.unknown')
}
function rss(bytes: number): string {
  return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
}
const ROUTE_PATH_KEYS: Record<GenevaRoute['path'], string> = {
  geneva: 'monitor.genevaDecisionsGeneva',
  direct: 'monitor.genevaDecisionsDirect',
  vpn: 'monitor.genevaDecisionsVpn',
  block: 'monitor.genevaDecisionsBlock',
  '': 'monitor.genevaRoutePending',
}
function routePathLabel(path: GenevaRoute['path']): string {
  return t(ROUTE_PATH_KEYS[path] ?? 'monitor.unknown')
}
// The window counts admission checks only, so an empty window has no share to
// show; report the sample count instead.
function dnsShare(): string {
  const w = geneva.value?.dns_window
  if (!w || !w.checked) return t('monitor.genevaDNSNoSamples')
  return t('monitor.genevaDNSShare', { missing: w.missing, checked: w.checked,
    percent: (100 * w.missing / w.checked).toFixed(1) })
}

const canPause = computed(() => geneva.value && !['disabled', 'paused'].includes(geneva.value.state) && geneva.value.reason !== 'platform')
const controlling = ref(false)

// Strategy history actions; runtime only, never touches the draft.
async function removeStrategy(id: string) {
  if (controlling.value) return
  controlling.value = true
  try {
    await api.genevaStrategyDelete(id)
    message.success(t('monitor.strategyRemoved'))
  } catch (e) {
    if (e instanceof ApiError && e.status === 503) message.error(t('monitor.genevaControlUnavailable'))
    else message.error(t('monitor.strategyFailed', { error: String(e) }))
  } finally {
    controlling.value = false
    void refresh().catch(() => {})
  }
}

async function clearStrategies() {
  if (controlling.value) return
  controlling.value = true
  try {
    await api.genevaStrategiesClear()
    message.success(t('monitor.strategyCleared'))
  } catch (e) {
    if (e instanceof ApiError && e.status === 503) message.error(t('monitor.genevaControlUnavailable'))
    else message.error(t('monitor.strategyFailed', { error: String(e) }))
  } finally {
    controlling.value = false
    void refresh().catch(() => {})
  }
}

// Runtime control only: never touches the draft or applies anything.
async function control(action: 'pause' | 'resume') {
  if (controlling.value) return
  controlling.value = true
  try {
    await (action === 'pause' ? api.genevaPause() : api.genevaResume())
    message.success(t(action === 'pause' ? 'monitor.genevaPauseDone' : 'monitor.genevaResumeDone'))
  } catch (e) {
    if (e instanceof ApiError && e.status === 503) message.error(t('monitor.genevaControlUnavailable'))
    else message.error(t('monitor.genevaControlFailed', { error: String(e) }))
  } finally {
    controlling.value = false
    void refresh().catch(() => {})
  }
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.monitor') }}</h1>
    <div class="grid">
      <div class="card">
        <Server :size="20" />
        <span class="label">{{ t('monitor.cConnections') }}</span>
        <strong>{{ st?.connections ?? 0 }}</strong>
      </div>
      <div class="card">
        <Layers :size="20" />
        <span class="label">{{ t('monitor.cGroups') }}</span>
        <strong>{{ st?.groups ?? 0 }}</strong>
      </div>
      <div class="card">
        <Users :size="20" />
        <span class="label">{{ t('monitor.cOnline') }}</span>
        <strong>{{ st?.online_devices ?? 0 }}</strong>
      </div>
      <div class="card">
        <ShieldCheck :size="20" />
        <span class="label">{{ t('monitor.intercept') }}</span>
        <strong>{{ st?.firewall ? t('conn.on') : t('conn.off') }}</strong>
      </div>
      <div class="card">
        <Globe :size="20" />
        <span class="label">{{ t('monitor.cDNS') }}</span>
        <strong>{{ st?.dns || '—' }}</strong>
      </div>
      <div class="card">
        <ArrowDown :size="20" />
        <span class="label">{{ t('conn.in') }}</span>
        <strong>{{ mbit(down) }}</strong>
      </div>
      <div class="card">
        <ArrowUp :size="20" />
        <span class="label">{{ t('conn.out') }}</span>
        <strong>{{ mbit(up) }}</strong>
      </div>
    </div>

    <section v-if="geneva" class="geneva">
      <h2>{{ t('settings.genevaTitle') }}</h2>
      <template v-if="applied?.geneva?.enabled">
        <p v-if="!hasSplit || !st?.sources" class="notice">
          {{ t(hasSplit ? 'monitor.noSources' : 'clients.noSplit') }}
          <RouterLink to="/network/clients">{{ t('nav.clients') }}</RouterLink>
        </p>
        <p v-else-if="!st.firewall" class="notice">{{ t('monitor.noFirewall') }}</p>
        <p v-else class="hint">{{ t('monitor.genevaIntro') }}</p>
        <p v-if="!hasVPN" class="hint">{{ t('monitor.noVPN') }}</p>
        <dl class="facts">
          <dt>{{ t('monitor.sources') }}</dt><dd>{{ st?.sources ?? 0 }}</dd>
          <template v-if="geneva.skipped">
            <dt>{{ t('monitor.observed') }}</dt><dd>{{ geneva.observed }}</dd>
            <dt>{{ t('monitor.skippedDNS') }}</dt><dd>{{ dnsShare() }}</dd>
            <dt>{{ t('monitor.skippedName') }}</dt><dd>{{ geneva.skipped.name }}</dd>
            <dt>{{ t('monitor.skippedProtocol') }}</dt><dd>{{ geneva.skipped.unsupported }}</dd>
            <dt>{{ t('monitor.skippedProtected') }}</dt><dd>{{ geneva.skipped.protected }}</dd>
          </template>
        </dl>
      </template>
      <dl class="facts">
        <dt>{{ t('monitor.genevaState') }}</dt>
        <dd :class="{ live: running }">{{ running ? t('monitor.genevaRunning') : stateLabel(geneva.state) }}</dd>
        <dt>{{ t('monitor.genevaReason') }}</dt><dd>{{ reasonLabel(geneva.reason) }}</dd>
        <dt>{{ t('monitor.genevaProcesses') }}</dt>
        <dd>{{ geneva.effective_processes }} / {{ geneva.processes }}</dd>
        <dt>{{ t('monitor.genevaWorkers') }}</dt>
        <dd>{{ geneva.effective_workers }} / {{ geneva.workers }}</dd>
        <dt>{{ t('monitor.genevaSearches') }}</dt><dd>{{ geneva.active_searches }}</dd>
        <dt>{{ t('monitor.genevaQueued') }}</dt><dd>{{ geneva.queued }}</dd>
        <dt>{{ t('monitor.genevaSlots') }}</dt><dd>{{ geneva.active_slots }}</dd>
        <template v-if="geneva.connected !== undefined">
          <dt :title="t('monitor.genevaConnectedHint')">{{ t('monitor.genevaConnected') }}</dt>
          <dd>{{ geneva.connected }}</dd>
        </template>
        <dt>{{ t('monitor.genevaRetryAfter') }}</dt><dd>{{ geneva.retry_after_seconds }} {{ t('monitor.secondsUnit') }}</dd>
        <dt>{{ t('monitor.genevaReused') }}</dt><dd>{{ geneva.reused }}</dd>
        <dt>{{ t('monitor.genevaChildRss') }}</dt><dd>{{ rss(geneva.child_rss_bytes) }}</dd>
        <template v-if="geneva.remaining_seconds !== undefined">
          <dt>{{ t('monitor.genevaRemaining') }}</dt><dd>{{ geneva.remaining_seconds }} {{ t('monitor.secondsUnit') }}</dd>
        </template>
      </dl>
      <template v-if="genevaOn">
        <h3>{{ t('monitor.genevaRoutes') }}</h3>
        <ul v-if="geneva.routes?.length" class="jobs routes">
          <li v-for="r in geneva.routes" :key="`${r.host}:${r.port}:${r.state}:${r.path}`">
            {{ r.host }}:{{ r.port }} · {{ routePathLabel(r.path) }}
            <span class="label"> · {{ t(r.state === 'confirmed' ? 'monitor.genevaConfirmed' : 'monitor.genevaProbable') }}</span>
          </li>
        </ul>
        <p v-else class="hint">{{ t('monitor.genevaRoutesNone') }}</p>
      </template>
      <ul v-if="geneva.jobs && geneva.jobs.length" class="jobs">
        <li v-for="job in geneva.jobs" :key="`${job.host}:${job.port}`">{{ job.host }}:{{ job.port }} · {{ stateLabel(job.state) }}<span v-if="job.workers"> · {{ t('monitor.genevaWorkers') }}: {{ job.workers }}</span></li>
      </ul>
      <h3>{{ t('monitor.genevaDetection') }}</h3>
      <ul class="detection">
        <li>{{ t('monitor.reachable') }}: {{ geneva.detection.reachable }}</li>
        <li>{{ t('monitor.genevaSuspected') }}: {{ geneva.detection.suspected }}</li>
        <li>{{ t('monitor.genevaConfirmed') }}: {{ geneva.detection.confirmed }}</li>
        <li>{{ t('monitor.genevaProbable') }}: {{ geneva.detection.probable }}</li>
        <li>{{ t('monitor.genevaInconclusive') }}: {{ geneva.detection.inconclusive }}</li>
      </ul>
      <h3>{{ t('monitor.genevaDecisions') }}</h3>
      <dl class="facts">
        <dt>{{ t('monitor.genevaDecisionsVpn') }}</dt><dd>{{ geneva.decisions.vpn }}</dd>
        <dt>{{ t('monitor.genevaDecisionsBlock') }}</dt><dd>{{ geneva.decisions.block }}</dd>
        <dt>{{ t('monitor.genevaDecisionsDirect') }}</dt><dd>{{ geneva.decisions.direct }}</dd>
        <dt>{{ t('monitor.genevaDecisionsGeneva') }}</dt><dd>{{ geneva.decisions.geneva }}</dd>
        <dt>{{ t('monitor.genevaRejected') }}</dt><dd>{{ geneva.rejected }}</dd>
      </dl>
      <template v-if="geneva.strategies && geneva.strategies.length">
        <h3>{{ t('monitor.genevaStrategies') }}</h3>
        <div class="history-scroll">
        <table class="strategies">
          <thead>
            <tr>
              <th>{{ t('monitor.strategyName') }}</th>
              <th>{{ t('monitor.strategyDomains') }}</th>
              <th>{{ t('monitor.strategyRating') }}</th>
              <th>✓/✗</th>
              <th>{{ t('monitor.strategyLastSuccess') }}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in geneva.strategies" :key="s.id">
              <td><code>{{ s.strategy }}</code><br>{{ [s.http && 'HTTP', s.https && 'HTTPS'].filter(Boolean).join(' · ') }}</td>
              <td>{{ s.domains }}</td>
              <td>{{ Math.round(100 * s.rating) }}%</td>
              <td>{{ s.successes }}/{{ s.failures }}</td>
              <td>{{ s.last_success ? new Date(s.last_success * 1000).toLocaleString() : '—' }}</td>
              <td><NButton size="small" :disabled="controlling" @click="removeStrategy(s.id)">{{ t('monitor.strategyRemove') }}</NButton></td>
            </tr>
          </tbody>
        </table>
        </div>
        <div class="controls">
          <NButton size="small" :disabled="controlling" @click="clearStrategies">{{ t('monitor.strategyClear') }}</NButton>
        </div>
      </template>
      <div class="controls">
        <NButton v-if="canPause" :disabled="controlling" @click="control('pause')">{{ t('monitor.genevaPause') }}</NButton>
        <NButton v-else-if="geneva.state === 'paused'" :disabled="controlling" @click="control('resume')">{{ t('monitor.genevaResume') }}</NButton>
      </div>
    </section>
  </div>
</template>

<style scoped>
.live{color:var(--ok);font-weight:600}
.notice{color:var(--warn)}
.notice a{color:var(--accent)}
.routes{max-height:16rem;overflow-y:auto}
.page{padding:16px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(180px,1fr));gap:12px;margin-top:12px}
.card{display:flex;flex-direction:column;gap:6px;padding:14px;border:1px solid var(--border);border-radius:10px;background:var(--surface)}
.label{color:var(--muted);font-size:13px}
strong{font-size:20px}
.geneva{margin-top:20px;padding:14px;border:1px solid var(--border);border-radius:10px;background:var(--surface)}
h2{font-size:16px;margin-bottom:6px}
h3{font-size:14px;margin:10px 0 6px}
.hint{color:var(--muted)}
.facts{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:6px 16px;margin:8px 0;overflow-wrap:anywhere}
.facts dt{color:var(--muted);font-size:13px;display:inline}
.facts dd{margin:0;font-size:13px}
.detection{margin:0;padding-left:18px;font-size:13px}
.jobs{margin:6px 0;padding-left:18px;font-size:13px;overflow-wrap:anywhere}
.history-scroll{overflow-x:auto;max-height:28rem}
.strategies code{display:inline-block;min-width:12rem;max-width:22rem;overflow-wrap:anywhere}
.strategies{width:100%;border-collapse:collapse;font-size:13px;margin:6px 0}
.strategies th,.strategies td{border-bottom:1px solid var(--border);padding:4px 8px;text-align:left;overflow-wrap:anywhere}
.controls{margin-top:10px}
</style>
