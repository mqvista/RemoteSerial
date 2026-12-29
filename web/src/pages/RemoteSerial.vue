<script setup lang="ts">
// 远端的一个串口：收发经控制端转接，内容与本机的串口相同；设置只有与使用直接有关的几项（R-016）。
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import LinkLine from '@/ui/LinkLine.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SerialForm from '@/serial/SerialForm.vue'
import Traffic from '@/serial/Traffic.vue'
import { api, type BridgeChange, type BridgeConfig } from '@/api'
import { confirm, toast } from '@/ui/feedback'
import { useRemoteBridge } from '@/remote/bridge'
import { status } from '@/stores/status'
import { bridgePort, channelNames, codeText, portName, remoteName, remoteStateText, serialUse, useText, virtualName } from '@/stores/devices'
import { formatRate, listText, sinceText } from '@/utils/format'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ id: string; device: string; tab?: string }>()
const router = useRouter()
const remote = computed(() => status.value?.remotes.find((r) => r.id === props.id))
const info = computed(() => remote.value?.info?.devices.find((d) => d.id === props.device))
const forward = computed(() => remote.value?.forwards.find((f) => f.target === 'serial' && f.device === props.device))
const { view, patch, online, load } = useRemoteBridge(
  () => props.id,
  () => props.device,
)
const bridge = computed(() => view.value?.status)
const name = computed(() => info.value?.name || portName(info.value?.port) || props.device)
// 远端或它的这个串口已删除
watch(
  () => (!status.value ? '' : !remote.value ? 'overview' : online.value && remote.value.info && !info.value ? 'remote' : ''),
  (to) => to && router.replace(to === 'remote' ? { name: 'remote', params: { id: props.id, tab: '' } } : { name: 'overview' }),
  { immediate: true },
)

const line = computed(() => {
  const r = remote.value
  if (!r) return null
  const b = online.value ? bridge.value : undefined
  const use = b && serialUse(b)
  const mine = !!forward.value?.clients || !!forward.value?.virtualOpen
  return {
    left: b ? bridgePort(b) : portName(info.value?.port),
    leftSub: listText(remoteName(r), b?.active ?? info.value?.params),
    active: use === 'used',
    via: use === 'used' && mine ? channelNames[r.channel]() : '',
    rates: b && use === 'used' ? [{ label: m('serial.rx'), value: formatRate(b.rateFromDevice) }, { label: m('serial.tx'), value: formatRate(b.rateToDevice) }] : [],
    right: !online.value ? remoteStateText(r) : b ? useText(b) : codeText(info.value?.code),
    rightSub: b ? sinceText(b.clientSince) : '',
    problem: b?.enabled && b.problem ? payloadText(b.problem) : '',
  }
})

const tabs = computed(() => [
  { label: m('serial.traffic'), to: { name: 'remote-serial', params: { id: props.id, device: props.device, tab: '' } }, active: !props.tab },
  { label: m('nav.settings'), to: { name: 'remote-serial', params: { id: props.id, device: props.device, tab: 'settings' } }, active: props.tab === 'settings' },
])

// ---- 启停与断开使用者 ----
const busy = ref(false)
/** 会中断正在使用的人时先问。 */
const agreed = async (label: string) => !bridge.value?.client || (await confirm(label, m('serial.interrupts', { user: bridge.value.client }), label))
async function run(change: () => Promise<unknown>): Promise<boolean> {
  busy.value = true
  try {
    await change()
    return true
  } catch (e) {
    toast.fail(e)
    return false
  } finally {
    await load()
    busy.value = false
  }
}
async function act(action: 'start' | 'stop' | 'kick', label: string) {
  if (action !== 'start' && !(await agreed(label))) return
  await run(async () => {
    const r = await api.bridgeAction(props.device, action, props.id)
    if (r.problem) toast.warn(payloadText(r.problem))
  })
}

// ---- 设置 ----
const pick = (c: BridgeConfig): Required<BridgeChange> => ({ name: c.name, baud: Number(c.baud) || 0, dataBits: c.dataBits, parity: c.parity, stopBits: c.stopBits, clientPolicy: c.clientPolicy })
const draft = ref<BridgeConfig>()
const saved = ref<Required<BridgeChange>>() // 打开设置时远端的内容
const revert = () => {
  const c = view.value?.config
  draft.value = c && JSON.parse(JSON.stringify(c))
  saved.value = c && pick(c)
}
/** 与打开时不同的几项：只提交它们，别人同时改了其他的不受影响。 */
const change = computed<BridgeChange>(() => {
  const [now, was] = [draft.value && pick(draft.value), saved.value]
  return now && was ? Object.fromEntries(Object.entries(now).filter(([k, v]) => v !== was[k as keyof BridgeChange])) : {}
})
const dirty = computed(() => Object.keys(change.value).length > 0)
// 没有改动时跟着远端更新
watch([() => props.device, () => props.id, view], () => dirty.value || revert(), { immediate: true })
watch([() => props.device, () => props.id], () => (draft.value = saved.value = undefined), { flush: 'sync' })
const why = computed(() => (!online.value ? m('remote.notOnline') : m('update.tooOld')))
async function save() {
  if (!(await agreed(m('ui.save')))) return
  if (await run(() => api.updateBridge(props.device, change.value, props.id))) {
    revert()
    toast.ok(m('ui.saved'))
  }
}
</script>

<template>
  <Page v-if="remote && line" :title="name" :tabs="tabs">
    <template #actions>
      <Btn :disabled="!online || !bridge?.client || busy" :why="online ? m('serial.idle') : m('remote.notOnline')" @click="act('kick', m('serial.disconnectUser'))">{{ m('serial.disconnectUser') }}</Btn>
      <Btn v-if="bridge?.enabled !== false" :alt="m('serial.startSharing')" :busy="busy" :disabled="!online || !bridge" :why="m('remote.notOnline')" @click="act('stop', m('serial.stopSharing'))">{{ m('serial.stopSharing') }}</Btn>
      <Btn v-else kind="primary" :alt="m('serial.stopSharing')" :busy="busy" :disabled="!online" :why="m('remote.notOnline')" @click="act('start', m('serial.startSharing'))">{{ m('serial.startSharing') }}</Btn>
    </template>
    <template #link><LinkLine icon="serial" v-bind="line" /></template>
    <AlertBar v-if="!online && remote.problem" :kind="remote.state === 'pairing' ? 'warn' : 'err'">{{ payloadText(remote.problem) }}</AlertBar>
    <template v-if="tab === 'settings'">
      <template v-if="draft">
        <SerialForm v-model="draft" common :disabled="!online || !patch" :title="online && patch ? undefined : why" />
        <SaveBar :dirty="dirty && online && patch" :busy="busy" @save="save" @revert="revert" />
      </template>
    </template>
    <Traffic v-else-if="bridge" :key="id + '/' + device" :bridge="bridge" :remote="id">
      <template #access>
        <Facts :title="m('serial.access')">
          <Fact :label="m('remote.localPort')" :value="forward?.listening ? `127.0.0.1:${forward.port}` : m('ui.off')">
            <template #action><CopyButton :text="`127.0.0.1:${forward?.port}`" :disabled="!forward?.listening" :why="m('ui.off')" /></template>
          </Fact>
          <Fact :label="m('virtual.serial')" :value="virtualName(forward?.virtualPort) || m('ui.off')">
            <template #action><CopyButton :text="forward?.virtualPort ?? ''" :disabled="!forward?.virtualPort" :why="m('ui.off')" /></template>
          </Fact>
        </Facts>
      </template>
    </Traffic>
  </Page>
</template>
