<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { session, store } from '../store'

const { t } = useI18n()
const cfg = computed(() => store.state.config!)
const hasSplit = computed(() => cfg.value.networks?.some(n => n.mode === 'split') || cfg.value.clients?.some(c => c.mode === 'split'))
// Never append a conflicting subnet or turn an existing Off/Full policy into Split.
const canAdd = computed(() => !cfg.value.networks?.length && session.primaryLAN && session.network.includes('.'))
function enableSplit() {
  if (canAdd.value) cfg.value.networks = [{ name: 'LAN', cidr: session.network, mode: 'split' }]
}
</script>

<template>
  <div v-if="!hasSplit" class="notice">
    <span>{{ t('clients.noSplit') }}</span>
    <NButton v-if="canAdd" size="small" secondary @click="enableSplit">{{ t('clients.addSplit', { network: session.network }) }}</NButton>
    <RouterLink v-else-if="$route.name !== 'clients'" to="/network/clients">{{ t('nav.clients') }}</RouterLink>
  </div>
</template>

<style scoped>
.notice{display:flex;flex-wrap:wrap;gap:10px;align-items:center;color:var(--warn);margin:14px 0}
a{color:var(--accent)}
</style>
