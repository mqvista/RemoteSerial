<script setup lang="ts">
// 远端的一个串口：收发经控制端转接，内容与本机的串口相同（R-016）。
import { computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import LinkLine from '@/ui/LinkLine.vue'
import Traffic from '@/serial/Traffic.vue'
import { useRemoteBridge } from '@/remote/bridge'
import { status } from '@/stores/status'
import { bridgePort, channelNames, codeText, portName, remoteName, remoteStateText, serialUse, useText, virtualName } from '@/stores/devices'
import { formatRate, listText, sinceText } from '@/utils/format'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ id: string; device: string }>()
const router = useRouter()
const remote = computed(() => status.value?.remotes.find((r) => r.id === props.id))
const info = computed(() => remote.value?.info?.devices.find((d) => d.id === props.device))
const forward = computed(() => remote.value?.forwards.find((f) => f.target === 'serial' && f.device === props.device))
const { view, online } = useRemoteBridge(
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
</script>

<template>
  <Page v-if="remote && line" :title="name">
    <template #link><LinkLine icon="serial" v-bind="line" /></template>
    <AlertBar v-if="!online && remote.problem" :kind="remote.state === 'pairing' ? 'warn' : 'err'">{{ payloadText(remote.problem) }}</AlertBar>
    <Traffic v-if="bridge" :key="id + '/' + device" :bridge="bridge" :remote="id">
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
