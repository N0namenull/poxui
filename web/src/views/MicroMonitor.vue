<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, useMessage } from 'naive-ui'
import { Server, Layers, Users, ArrowDown, ArrowUp, Globe, ShieldCheck } from '@lucide/vue'
import { store } from '../store'
import { api, ApiError } from '../api'
import { useStats } from '../useStats'
import { mbit } from '../format'
import type { GenevaStatus } from '../types'

const { t } = useI18n()
const message = useMessage()
const st = computed(() => store.state.status)
const geneva = computed(() => st.value?.geneva)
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

const canPause = computed(() => geneva.value && !['disabled', 'paused'].includes(geneva.value.state) && geneva.value.reason !== 'platform')
const controlling = ref(false)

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
      <p class="hint">{{ t('monitor.genevaIntro') }}</p>
      <dl class="facts">
        <dt>{{ t('monitor.genevaState') }}</dt><dd>{{ stateLabel(geneva.state) }}</dd>
        <dt>{{ t('monitor.genevaReason') }}</dt><dd>{{ reasonLabel(geneva.reason) }}</dd>
        <dt>{{ t('monitor.genevaWorkers') }}</dt>
        <dd>{{ geneva.effective_workers }} / {{ geneva.workers }}</dd>
        <dt>{{ t('monitor.genevaQueued') }}</dt><dd>{{ geneva.queued }}</dd>
        <dt>{{ t('monitor.genevaSlots') }}</dt><dd>{{ geneva.active_slots }}</dd>
        <dt>{{ t('monitor.genevaRetryAfter') }}</dt><dd>{{ geneva.retry_after_seconds }} {{ t('monitor.secondsUnit') }}</dd>
        <dt>{{ t('monitor.genevaChildRss') }}</dt><dd>{{ rss(geneva.child_rss_bytes) }}</dd>
        <template v-if="geneva.remaining_seconds !== undefined">
          <dt>{{ t('monitor.genevaRemaining') }}</dt><dd>{{ geneva.remaining_seconds }} {{ t('monitor.secondsUnit') }}</dd>
        </template>
      </dl>
      <h3>{{ t('monitor.genevaDetection') }}</h3>
      <ul class="detection">
        <li>{{ t('monitor.genevaSuspected') }}: {{ geneva.detection.suspected }}</li>
        <li>{{ t('monitor.genevaConfirmed') }}: {{ geneva.detection.confirmed }}</li>
        <li>{{ t('monitor.genevaProbable') }}: {{ geneva.detection.probable }}</li>
        <li>{{ t('monitor.genevaInconclusive') }}: {{ geneva.detection.inconclusive }}</li>
      </ul>
      <p class="hint">{{ t('monitor.genevaDecisions') }}: {{ geneva.decisions.vpn }} / {{ geneva.decisions.block }} / {{ geneva.decisions.direct }} / {{ geneva.decisions.geneva }} · {{ t('monitor.genevaRejected') }}: {{ geneva.rejected }}</p>
      <div class="controls">
        <NButton v-if="canPause" :disabled="controlling" @click="control('pause')">{{ t('monitor.genevaPause') }}</NButton>
        <NButton v-else-if="geneva.state === 'paused'" :disabled="controlling" @click="control('resume')">{{ t('monitor.genevaResume') }}</NButton>
      </div>
    </section>
  </div>
</template>

<style scoped>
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
.controls{margin-top:10px}
</style>
