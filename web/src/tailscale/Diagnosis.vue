<script setup lang="ts">
import { computed, ref } from 'vue'
import Btn from '@/ui/Btn.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import SectionHead from '@/ui/SectionHead.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { NetcheckReport, RegionLatency } from '@/api'
import { m } from '@/i18n/msg'

defineProps<{ disabled: boolean; why: string }>()
const report = ref<NetcheckReport | null>(null)
const busy = ref(false)
async function run() {
  busy.value = true
  try {
    report.value = await api.netcheck()
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
const yes = (v?: boolean) => (v === undefined ? '' : v ? m('ui.yes') : m('ui.no'))
const usable = (v?: boolean) => (v === undefined ? '' : v ? m('ui.available') : m('ui.unavailable'))
const mapping = computed(() => {
  const r = report.value
  if (!r) return ''
  return [r.upnp && 'UPnP', r.pmp && 'NAT-PMP', r.pcp && 'PCP'].filter(Boolean).join(', ') || m('ui.unavailable')
})
const regions = computed(() => [...(report.value?.regions ?? [])].sort((a, b) => a.latencyMs - b.latencyMs))
const longest = computed(() => Math.max(1, ...regions.value.map((r) => r.latencyMs)))
const columns = computed<Column<RegionLatency>[]>(() => [
  { key: 'name', title: m('channel.relays'), width: '30%', text: (r) => r.name },
  { key: 'ms', title: m('ui.latency'), width: '88px', kind: 'num', text: (r) => `${Math.round(r.latencyMs)} ms` },
  { key: 'bar', title: '' },
])
</script>

<template>
  <SectionHead :title="m('tailscale.diagnosis')"><Btn :busy="busy" :disabled="disabled" :why="why" @click="run">{{ report ? m('tailscale.runAgain') : m('tailscale.run') }}</Btn></SectionHead>
  <div class="cols">
    <Facts>
      <Fact label="UDP" :value="usable(report?.udp)" />
      <Fact label="IPv4" :value="usable(report?.ipv4)" />
      <Fact label="IPv6" :value="usable(report?.ipv6)" />
      <Fact :label="m('tailscale.hardNat')" :value="yes(report?.hardNAT)" />
    </Facts>
    <Facts>
      <Fact :label="m('tailscale.publicAddress')" :value="report?.globalV4 || report?.globalV6" />
      <Fact :label="m('tailscale.portMapping')" :value="mapping" />
      <Fact :label="m('tailscale.captivePortal')" :value="yes(report?.captivePortal)" />
      <Fact :label="m('tailscale.took')" :value="report ? `${(report.tookMs / 1000).toFixed(1)} s` : ''" />
    </Facts>
  </div>
  <DataGrid v-if="report" :label="m('channel.relays')" :columns="columns" :rows="regions" :row-key="(r) => r.id">
    <template #bar="{ row }"><i class="meter" :class="{ best: row.preferred }" :style="{ width: (row.latencyMs / longest) * 100 + '%' }" /></template>
  </DataGrid>
</template>

<style scoped>
.cols {
  padding-top: 0;
}
.meter {
  display: block;
  height: 4px;
  min-width: 2px;
  border-radius: 2px;
  background: #c3c9d1;
}
.best {
  background: var(--ok);
}
</style>
