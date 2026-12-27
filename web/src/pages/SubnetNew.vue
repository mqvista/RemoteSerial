<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Icon from '@/ui/Icon.vue'
import Seg from '@/ui/Seg.vue'
import TextBox from '@/ui/TextBox.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { InterfaceInfo } from '@/api'
import { loadSubnets, subnets, subnetSlug } from '@/stores/devices'
import { status } from '@/stores/status'
import { m } from '@/i18n/msg'

const router = useRouter()
const ifaces = ref<InterfaceInfo[] | null>(null)
const all = ref(false)
const custom = ref('')
const busy = ref(false)
// 由 luci-app-tailscale-community 管理时，它保存设置会用自己的列表覆盖这里的
const luciManaged = computed(() => status.value?.tailscale.backend === 'system' && !!status.value.tailscale.system?.luciApp)
const rows = computed(() => (ifaces.value ?? []).filter((i) => all.value || !i.hidden))

onMounted(async () => {
  void loadSubnets()
  try {
    ifaces.value = (await api.interfaces()).interfaces
  } catch (e) {
    toast.fail(e)
  }
})
async function share(cidr: string) {
  cidr = cidr.trim()
  if (!cidr) return
  busy.value = true
  try {
    subnets.value = await api.setRoutes([...new Set([...subnets.value.advertised, cidr])])
    // 后端会把 192.168.1.5/24 规整成网段，按规整后的跳转
    const added = subnets.value.advertised.at(-1) ?? cidr
    await router.replace({ name: 'subnet', params: { slug: subnetSlug(subnets.value.advertised.includes(cidr) ? cidr : added) } })
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
const columns = computed<Column<InterfaceInfo>[]>(() => [
  { key: 'cidr', title: m('subnet.subnet'), width: '28%', text: (i) => i.cidr },
  { key: 'name', title: m('subnet.interface'), text: (i) => i.name },
  { key: 'ip', title: m('subnet.localAddress'), width: '22%', wide: true, text: (i) => i.ip },
  { key: 'act', title: '', width: '112px', kind: 'act' },
])
</script>

<template>
  <Page :title="m('subnet.addTitle')">
    <AlertBar v-if="luciManaged">{{ m('subnet.luciManaged') }}</AlertBar>
    <div class="tools">
      <TextBox v-model="custom" :label="m('subnet.subnet')" :width="200" placeholder="192.168.10.0/24" @keydown.enter="share(custom)" />
      <Btn kind="primary" :busy="busy" :disabled="!custom.trim()" :why="m('subnet.enterSubnet')" @click="share(custom)">{{ m('subnet.share') }}</Btn>
      <span class="grow" />
      <Seg v-model="all" :label="m('subnet.interface')" :options="[{ value: false, label: m('subnet.physical') }, { value: true, label: m('ui.all') }]" />
    </div>
    <DataGrid :label="m('subnet.interface')" :columns="columns" :rows="rows" :row-key="(i) => i.name + i.cidr" :empty="ifaces ? m('ui.none') : ''">
      <template #lead><Icon name="net" /></template>
      <template #act="{ row }">
        <span class="set"><Btn :busy="busy" :disabled="subnets.advertised.includes(row.cidr)" :why="m('subnet.shared')" @click="share(row.cidr)">{{ subnets.advertised.includes(row.cidr) ? m('subnet.shared') : m('subnet.share') }}</Btn></span>
      </template>
    </DataGrid>
  </Page>
</template>
