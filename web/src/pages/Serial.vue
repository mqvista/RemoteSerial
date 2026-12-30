<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Btn from '@/ui/Btn.vue'
import LinkLine from '@/ui/LinkLine.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SerialForm from '@/serial/SerialForm.vue'
import Recordings from '@/serial/Recordings.vue'
import Traffic from '@/serial/Traffic.vue'
import { useSerialDraft } from '@/serial/draft'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import { refresh, status } from '@/stores/status'
import { bridgeName, bridgePort, clientVia, serialUse, useText } from '@/stores/devices'
import { formatRate, listText, sinceText } from '@/utils/format'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ id: string; tab?: string }>()
const router = useRouter()
const bridge = computed(() => status.value?.bridges.find((b) => b.id === props.id))
const tab = computed(() => props.tab || 'traffic')
const tabs = computed(() => [
  { label: m('serial.traffic'), to: { name: 'serial', params: { id: props.id, tab: '' } }, active: tab.value === 'traffic' },
  { label: m('serial.recordings'), to: { name: 'serial', params: { id: props.id, tab: 'recordings' } }, active: tab.value === 'recordings' },
  { label: m('nav.settings'), to: { name: 'serial', params: { id: props.id, tab: 'settings' } }, active: tab.value === 'settings' },
])
// 已删除的串口：状态到了却没有它
watch(() => status.value && !bridge.value, (gone) => gone && router.replace({ name: 'overview' }), { immediate: true })

const line = computed(() => {
  const b = bridge.value
  if (!b) return null
  const use = serialUse(b)
  const via = clientVia(b)
  const problem = b.problem ?? b.virtualProblem
  return {
    left: bridgePort(b) || m('serial.byUsb'),
    leftSub: b.active,
    active: use === 'used',
    via: via ? listText(via.channel, via.path) : '',
    rates: use === 'used' ? [{ label: m('serial.rx'), value: formatRate(b.rateFromDevice) }, { label: m('serial.tx'), value: formatRate(b.rateToDevice) }] : [],
    right: useText(b),
    rightSub: sinceText(b.clientSince),
    problem: b.enabled && problem ? payloadText(problem) : '',
  }
})

const busy = ref(false)
async function act(action: 'start' | 'stop' | 'kick', label: string) {
  const b = bridge.value
  if (!b) return
  if (action !== 'start' && b.client && !(await confirm(label, m('serial.interrupts', { user: b.client }), label))) return
  busy.value = true
  try {
    const r = await api.bridgeAction(b.id, action)
    if (r.problem) toast.warn(payloadText(r.problem))
    await refresh()
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}

const form = useSerialDraft()
const { draft, ports, busy: saving, dirty, portsLoading } = form
watch([() => props.id, tab], () => tab.value === 'settings' && form.load(props.id), { immediate: true })
async function save() {
  if (bridge.value?.client && !(await confirm(m('ui.save'), m('serial.interrupts', { user: bridge.value.client }), m('ui.save')))) return
  if (await form.save()) toast.ok(m('ui.saved'))
}
async function remove() {
  const name = bridge.value ? bridgeName(bridge.value) : props.id
  if (await confirm(m('serial.delete'), m('serial.deleteText', { name }), m('ui.delete'))) await form.remove(props.id)
}
</script>

<template>
  <Page v-if="bridge && line" :title="bridgeName(bridge)" :tabs="tabs">
    <template #actions>
      <Btn :disabled="!bridge.client || busy" :why="m('serial.idle')" @click="act('kick', m('serial.disconnectUser'))">{{ m('serial.disconnectUser') }}</Btn>
      <Btn v-if="bridge.enabled" :alt="m('serial.startSharing')" :busy="busy" @click="act('stop', m('serial.stopSharing'))">{{ m('serial.stopSharing') }}</Btn>
      <Btn v-else kind="primary" :alt="m('serial.stopSharing')" :busy="busy" @click="act('start', m('serial.startSharing'))">{{ m('serial.startSharing') }}</Btn>
    </template>
    <template #link><LinkLine icon="serial" v-bind="line" /></template>

    <Traffic v-if="tab === 'traffic'" :key="id" :bridge="bridge" />
    <Recordings v-else-if="tab === 'recordings'" :key="id" :bridge="bridge" />
    <template v-else-if="draft">
      <SerialForm v-model="draft" :ports="ports" :loading="portsLoading" @port="form.setPort" @by-usb="form.setByUSB" @rescan="form.loadPorts" />
      <SaveBar :dirty="dirty" :busy="saving" @save="save" @revert="form.revert">
        <Btn kind="danger" @click="remove">{{ m('serial.delete') }}</Btn>
      </SaveBar>
    </template>
  </Page>
</template>
