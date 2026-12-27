<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import Btn from '@/ui/Btn.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Icon from '@/ui/Icon.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { Peer, PingResult } from '@/api'
import { status } from '@/stores/status'
import { formatBytes, listText, systemName } from '@/utils/format'
import { m } from '@/i18n/msg'

const peers = ref<Peer[] | null>(null)
const pings = ref<Record<string, string>>({})
const testing = ref('')
let timer: number | undefined

async function load() {
  if (status.value?.tailscale.state !== 'Running') {
    peers.value = status.value ? [] : null
    return
  }
  try {
    peers.value = (await api.tailscalePeers()).peers.sort((a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name))
  } catch {
    // 节点刚停止时会失败，下一次再读
  }
}
onMounted(() => {
  void load()
  timer = window.setInterval(load, 5000)
})
onBeforeUnmount(() => window.clearInterval(timer))

function pingText(list: PingResult[]): string {
  const ok = list.filter((r) => r.ok)
  // 带路径的那种（disco）最有用；都不通时显示原始报错
  const best = ok.find((r) => r.endpoint || r.derp || r.peerRelay) ?? ok[0]
  if (!best) return list.find((r) => r.err)?.err || m('tailscale.noReply')
  const relay = best.peerRelay || best.derp
  const path = best.endpoint || (relay ? m('channel.relay', { name: relay }) : '')
  return listText(path, `${best.latencyMs.toFixed(0)} ms`)
}
async function ping(p: Peer) {
  testing.value = p.ip
  try {
    pings.value[p.ip] = pingText((await api.ping(p.ip)).results)
  } catch (e) {
    toast.fail(e)
  } finally {
    testing.value = ''
  }
}
function path(p: Peer): string {
  if (pings.value[p.ip]) return pings.value[p.ip]
  if (!p.online) return ''
  if (p.direct) return p.curAddr ?? m('channel.directPath')
  return p.relay ? m('channel.relay', { name: p.relay }) : ''
}
const columns = computed<Column<Peer>[]>(() => [
  { key: 'name', title: m('tailscale.node'), width: '26%', text: (p) => p.name.split('.')[0] || p.hostName },
  { key: 'ip', title: m('ui.address'), width: '14%', text: (p) => p.ip },
  { key: 'os', title: m('ui.system'), width: '10%', wide: true, text: (p) => systemName(p.os) },
  { key: 'state', title: m('ui.state'), width: '10%', text: (p) => (p.online ? m('ui.online') : m('ui.offline')) },
  { key: 'path', title: m('channel.path'), text: path },
  { key: 'rx', title: m('serial.rx'), width: '88px', kind: 'num', wide: true, label: m('serial.rx'), text: (p) => (p.rxBytes ? formatBytes(p.rxBytes) : '') },
  { key: 'tx', title: m('serial.tx'), width: '88px', kind: 'num', wide: true, label: m('serial.tx'), text: (p) => (p.txBytes ? formatBytes(p.txBytes) : '') },
  { key: 'act', title: '', width: '96px', kind: 'act' },
])
</script>

<template>
  <DataGrid :label="m('tailscale.peers')" :columns="columns" :rows="peers ?? []" :row-key="(p) => p.ip" :off="(p) => !p.online" :empty="peers ? m('ui.none') : ''">
    <template #lead><Icon name="pc" /></template>
    <template #act="{ row }">
      <span class="set"><Btn :busy="testing === row.ip" :disabled="!row.online" :why="m('ui.offline')" @click="ping(row)">{{ m('ui.test') }}</Btn></span>
    </template>
  </DataGrid>
</template>
