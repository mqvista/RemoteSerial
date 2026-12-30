<script setup lang="ts">
import { computed, ref } from 'vue'
import Group from '@/ui/Group.vue'
import Field from '@/ui/Field.vue'
import TextBox from '@/ui/TextBox.vue'
import SelectBox from '@/ui/SelectBox.vue'
import Combo from '@/ui/Combo.vue'
import Seg from '@/ui/Seg.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import { installDriver } from '@/settings/deploy'
import { status } from '@/stores/status'
import type { BridgeConfig, SerialPort } from '@/api'
import { isRaw, netAddress, portName, serialSource, type SerialSource } from '@/stores/devices'
import { BAUD_RATES } from './draft'
import { m } from '@/i18n/msg'

// common：远端的串口，只有与使用直接有关的几项（R-016）
const props = withDefaults(defineProps<{ ports?: SerialPort[]; loading?: boolean; common?: boolean; disabled?: boolean }>(), { ports: () => [] })
const emit = defineEmits<{ port: [name: string]; byUsb: [on: boolean]; rescan: [] }>()
const c = defineModel<BridgeConfig>({ required: true })

const portOptions = computed(() =>
  props.ports.map((p) => {
    const extra = [p.chip, p.usedBy && p.usedBy !== c.value.name ? m('serial.usedBy', { name: p.usedBy }) : ''].filter(Boolean).join(', ')
    return { value: p.name, label: extra ? `${portName(p.name)} (${extra})` : portName(p.name) }
  }),
)
const bauds = BAUD_RATES.map((b) => ({ value: b, label: String(b) }))
const dataBits = computed(() => [8, 7, 6, 5].map((n) => ({ value: n, label: m('serial.dataBits', { count: n }) })))
const parities = computed(() => [
  { value: 'N', label: m('serial.parityNone') },
  { value: 'O', label: m('serial.parityOdd') },
  { value: 'E', label: m('serial.parityEven') },
  { value: 'M', label: 'Mark' },
  { value: 'S', label: 'Space' },
])
const stopBits = computed(() => [1, 1.5, 2].map((n) => ({ value: n, label: m('serial.stopBits', { count: n }) })))

// 换到网络再换回来时，恢复原来选的串口
let local = { port: '', match: null as BridgeConfig['match'] }
const source = computed({
  get: () => serialSource(c.value.port),
  set: (to: SerialSource) => {
    const from = source.value
    if (to === from) return
    if (!from) local = { port: c.value.port, match: c.value.match }
    Object.assign(c.value, to ? { port: to + (from ? netAddress(c.value.port) : ''), match: null } : { ...local, virtual: false })
  },
})
const address = computed({
  get: () => netAddress(c.value.port),
  // 粘贴完整的地址时，形式跟着它
  set: (v: string) => (c.value.port = serialSource(v.trim()) ? v.trim() : source.value + v.trim()),
})
const fixed = computed(() => isRaw(c.value.port))
const undo = ref(0) // 没有改成时加一，让开关回到原来的样子
// 没有驱动时先问要不要装
async function setVirtual(on: boolean) {
  if (on && !status.value?.virtualSerial.installed && !(await installDriver('usbip-install'))) undo.value++
  else c.value.virtual = on
}
const byUSB = computed({ get: () => !!c.value.match, set: (v) => emit('byUsb', v) })
</script>

<template>
  <fieldset :disabled="disabled">
    <Group :title="m('serial.device')">
      <Field :label="m('ui.name')"><TextBox v-model="c.name" :placeholder="source ? address : portName(c.port)" /></Field>
      <Field v-if="!common" :label="m('serial.source')">
        <Seg v-model="source" :options="[{ value: '', label: m('serial.thisComputer') }, { value: 'rfc2217://', label: 'RFC2217' }, { value: 'socket://', label: m('serial.rawTcp') }]" />
      </Field>
      <Field v-if="!common && source" :label="m('remote.address')"><TextBox v-model="address" placeholder="192.168.10.10:2217" /></Field>
      <Field v-if="!common && !source" :label="m('serial.serialPort')">
        <Combo :model-value="c.port || null" :options="portOptions" :label="m('serial.serialPort')" :loading="loading" @update:model-value="emit('port', String($event))" @open="emit('rescan')" />
      </Field>
      <Field v-if="!common && !source" :label="m('serial.identifyBy')">
        <Seg v-model="byUSB" :options="[{ value: false, label: m('serial.byPort') }, { value: true, label: m('serial.byUsb') }]" />
      </Field>
      <Field v-if="!common && c.match" :label="m('serial.usbId')">
        <TextBox v-model="c.match.vid" label="VID" placeholder="VID" :width="72" mono />
        <TextBox v-model="c.match.pid" label="PID" placeholder="PID" :width="72" mono />
        <TextBox v-model="c.match.serial" :label="m('serial.serialNumber')" :placeholder="m('serial.serialNumber')" :width="200" mono />
      </Field>
    </Group>
    <Group :title="m('serial.params')">
      <Field :label="m('serial.baud')"><Combo v-model="c.baud" :options="bauds" :label="m('serial.baud')" :width="120" :disabled="disabled || fixed" :why="m('serial.rawOnly')" /></Field>
      <Field :label="m('serial.frame')">
        <SelectBox v-model="c.dataBits" :label="m('serial.frame')" :options="dataBits" :width="100" :disabled="fixed" :why="m('serial.rawOnly')" />
        <SelectBox v-model="c.parity" :label="m('serial.parity')" :options="parities" :width="112" :disabled="fixed" :why="m('serial.rawOnly')" />
        <SelectBox v-model="c.stopBits" :label="m('serial.stopBitsLabel')" :options="stopBits" :width="120" :disabled="fixed" :why="m('serial.rawOnly')" />
      </Field>
      <Field v-if="!common" :label="m('serial.openWhen')">
        <Seg v-model="c.openOnConnect" :options="[{ value: false, label: m('serial.openAlways') }, { value: true, label: m('serial.openOnUse') }]" />
      </Field>
    </Group>
    <Group v-if="!common" :title="m('serial.access')">
      <Field :label="m('serial.protocol')">
        <Seg v-model="c.mode" :options="[{ value: 'rfc2217', label: 'RFC2217' }, { value: 'raw', label: m('serial.rawTcp') }]" />
      </Field>
      <Field :label="m('serial.networkPort')"><TextBox v-model.number="c.tcpPort" type="number" :width="96" /></Field>
      <Field :label="m('serial.localPort')">
        <TextBox :model-value="c.localPort || ''" type="number" :width="96" :placeholder="m('ui.off')" @update:model-value="c.localPort = Number($event) || 0" />
      </Field>
      <Field v-if="source" :label="m('virtual.serial')">
        <SwitchBox :key="undo" :model-value="!!c.virtual" :disabled="!c.virtual && !status?.virtualSerial.supported" :why="m('virtual.unsupported')" @update:model-value="setVirtual(!!$event)" />
      </Field>
    </Group>
    <Group :title="m('serial.rules')">
      <Field :label="m('serial.whenInUse')">
        <Seg v-model="c.clientPolicy" :options="[{ value: 'replace', label: m('serial.replace') }, { value: 'reject', label: m('serial.reject') }]" />
      </Field>
      <Field v-if="!common" :label="source ? m('serial.whenLost') : m('serial.whenUnplugged')">
        <Seg v-model="c.disconnectOnUnplug" :options="[{ value: false, label: m('serial.keepUser') }, { value: true, label: m('serial.dropUser') }]" />
      </Field>
      <Field v-if="!common" :label="m('serial.idleTimeout')">
        <TextBox :model-value="c.idleTimeoutSec || ''" type="number" :width="96" :placeholder="m('ui.off')" @update:model-value="c.idleTimeoutSec = Number($event) || 0" />
        {{ m('serial.secondsUnit') }}
      </Field>
    </Group>
  </fieldset>
</template>

<style scoped>
/* 只用来一起停用，不占版面 */
fieldset {
  display: contents;
}
</style>
