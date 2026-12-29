<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Btn from '@/ui/Btn.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Icon from '@/ui/Icon.vue'
import SectionHead from '@/ui/SectionHead.vue'
import Group from '@/ui/Group.vue'
import Field from '@/ui/Field.vue'
import TextBox from '@/ui/TextBox.vue'
import SaveBar from '@/ui/SaveBar.vue'
import { toast } from '@/ui/feedback'
import { api, type Peer } from '@/api'
import { refresh, status } from '@/stores/status'
import { tailscaleStateText } from '@/stores/devices'
import PeerTools from '@/tailscale/PeerTools.vue'
import { peerName, searching, showAll, usePeers } from '@/tailscale/peers'
import { systemName } from '@/utils/format'
import { m } from '@/i18n/msg'

const router = useRouter()

// ---- tailnet 中运行着 rsagent 的设备 ----
const { peers, connecting, connect } = usePeers()
const found = computed(() => (peers.value ?? []).filter((p) => showAll.value || p.address))
const empty = computed(() => {
  const s = status.value
  if (s && s.tailscale.state !== 'Running') return tailscaleStateText(s.tailscale)
  return searching.value ? m('remote.searching') : peers.value ? m('ui.none') : ''
})
const columns = computed<Column<Peer>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '36%', text: peerName },
  { key: 'ip', title: m('ui.address'), text: (p) => p.ip },
  { key: 'os', title: m('ui.system'), width: '18%', wide: true, text: (p) => systemName(p.os) },
  { key: 'act', title: '', width: '120px', kind: 'act' },
])

// ---- 以地址连接 ----
const form = ref({ name: '', address: '', token: '' })
const busy = ref(false)
async function add() {
  busy.value = true
  try {
    const { id } = await api.addRemote({ name: form.value.name.trim(), address: form.value.address.trim(), token: form.value.token.trim() })
    await refresh()
    await router.replace({ name: 'remote', params: { id } })
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Page :title="m('remote.addTitle')">
    <SectionHead :title="m('remote.found')" :count="found.length"><PeerTools /></SectionHead>
    <DataGrid :label="m('remote.found')" :columns="columns" :rows="found" :row-key="(p) => p.ip" :off="(p) => !p.online" :empty="empty">
      <template #lead><Icon name="pc" /></template>
      <template #act="{ row }">
        <span class="set"><Btn :busy="connecting === row.ip" :disabled="!row.online && !row.remote" :why="m('ui.offline')" @click="connect(row)">{{ row.remote ? m('ui.view') : m('remote.connect') }}</Btn></span>
      </template>
    </DataGrid>
    <Group :title="m('remote.byAddress')">
      <Field :label="m('remote.address')"><TextBox v-model="form.address" :width="420" mono @keydown.enter="add" /></Field>
      <Field :label="m('remote.token')"><TextBox v-model="form.token" type="password" :width="420" :placeholder="m('ui.optional')" autocomplete="new-password" @keydown.enter="add" /></Field>
      <Field :label="m('ui.name')"><TextBox v-model="form.name" :placeholder="m('ui.optional')" @keydown.enter="add" /></Field>
    </Group>
    <SaveBar :dirty="!!form.address.trim()" :busy="busy" :label="m('remote.connect')" :revert-label="m('ui.clear')" @save="add" @revert="form = { name: '', address: '', token: '' }" />
  </Page>
</template>
