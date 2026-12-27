<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SelectBox from '@/ui/SelectBox.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import Tag from '@/ui/Tag.vue'
import TextBox from '@/ui/TextBox.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { InterfaceInfo } from '@/api'
import { refresh, status } from '@/stores/status'
import { channelLight, channelStateText } from '@/stores/devices'
import { m } from '@/i18n/msg'

const router = useRouter()
const access = computed(() => status.value?.access)
const state = computed(() => access.value?.direct)
const current = computed(() => {
  const c = access.value?.channels.direct
  return { enabled: !!c?.enabled, bind: c?.bind ?? '', port: (c?.port ?? 7891) as number | string }
})
const form = ref({ ...current.value })
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(current.value))
const revert = () => (form.value = { ...current.value })
watch(current, (now, old) => JSON.stringify(form.value) === JSON.stringify(old) && (form.value = { ...now }))

const ifaces = ref<InterfaceInfo[]>([])
onMounted(async () => {
  try {
    ifaces.value = (await api.interfaces()).interfaces
  } catch {
    // 只能选「全部」
  }
})
const binds = computed(() => {
  const list = ifaces.value.filter((i) => !i.hidden || i.ip === form.value.bind).map((i) => ({ value: i.ip, label: `${i.name} (${i.ip})` }))
  // 已保存的地址现在不在本机上，仍要看得到
  if (form.value.bind && !list.some((o) => o.value === form.value.bind)) list.push({ value: form.value.bind, label: form.value.bind })
  return [{ value: '', label: m('ui.all') }, ...list]
})

const addresses = ref<string[]>([])
watch(
  () => [state.value?.state, state.value?.listen, state.value?.fingerprint],
  async () => {
    addresses.value = []
    if (state.value?.state !== 'online') return
    try {
      addresses.value = (await api.channelAddress('direct')).addresses
    } catch {
      // 通道刚关闭
    }
  },
  { immediate: true },
)

const busy = ref(false)
async function save() {
  busy.value = true
  try {
    await api.setChannels({ direct: { ...form.value, port: Number(form.value.port) || 0 } })
    await refresh()
    toast.ok(m('ui.saved'))
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Page :title="m('channel.direct')">
    <template #tag><Tag v-if="state" :kind="channelLight(state.state) === 'on' ? 'ok' : state.state === 'error' ? 'err' : ''">{{ channelStateText(state.state) }}</Tag></template>
    <template #actions><Btn @click="router.push({ name: 'access', query: { token: 'new' } })">{{ m('access.newToken') }}</Btn></template>
    <AlertBar v-if="status && !access" kind="err">{{ m('access.unavailable') }}</AlertBar>
    <template v-if="access && state">
      <AlertBar v-if="state.state === 'error'" kind="err">{{ state.detail }}</AlertBar>
      <Group :title="m('channel.incoming')">
        <Field :label="m('channel.allow')"><SwitchBox v-model="form.enabled" /></Field>
        <Field :label="m('subnet.interface')"><SelectBox v-model="form.bind" :options="binds" /></Field>
        <Field :label="m('ui.port')"><TextBox v-model.number="form.port" type="number" :width="96" /></Field>
      </Group>
      <Group :title="m('channel.localAddress')">
        <Field :label="m('ui.address')">
          <span v-if="!addresses.length">–</span>
          <div v-else class="list">
            <div v-for="a in addresses" :key="a" class="set"><span class="mono clip" :title="a">{{ a }}</span><CopyButton :text="a" /></div>
          </div>
        </Field>
      </Group>
      <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="revert" />
    </template>
  </Page>
</template>

<style scoped>
.list {
  min-width: 0;
  max-width: 100%;
}
</style>
