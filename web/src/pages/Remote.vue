<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import Icon from '@/ui/Icon.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SelectBox from '@/ui/SelectBox.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import Tag from '@/ui/Tag.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { installDriver } from '@/settings/deploy'
import RemoteUpdate from '@/remote/RemoteUpdate.vue'
import { api } from '@/api'
import type { RemoteForwardConfig, RemoteState } from '@/api'
import { refresh, status } from '@/stores/status'
import { channelNames, codeOff, codeText, pathText, portName, remoteName, remoteStateText, virtualName } from '@/stores/devices'
import { sinceText, systemName } from '@/utils/format'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ id: string; tab?: string }>()
const router = useRouter()
const remote = computed(() => status.value?.remotes.find((r) => r.id === props.id))
watch(() => status.value && !remote.value, (gone) => gone && router.replace({ name: 'overview' }), { immediate: true })
const online = computed(() => remote.value?.state === 'online')
const isLocal = computed(() => status.value?.source === 'local')
const tabs = computed(() => [
  { label: m('remote.devices'), to: { name: 'remote', params: { id: props.id, tab: '' } }, active: !props.tab },
  { label: m('nav.settings'), to: { name: 'remote', params: { id: props.id, tab: 'settings' } }, active: props.tab === 'settings' },
])
const tagKind: Record<RemoteState, 'ok' | 'warn' | 'err' | ''> = { online: 'ok', pairing: 'warn', connecting: '', refused: 'err', offline: 'err', off: '' }

const busy = ref(false)
const undo = ref(0) // 没有改成时加一，让开关回到原来的样子
// lock 为假时不影响页面上的其他按钮
async function run(fn: () => Promise<unknown>, lock = true): Promise<boolean> {
  if (lock) busy.value = true
  try {
    await fn()
    return true
  } catch (e) {
    toast.fail(e)
    undo.value++
    return false
  } finally {
    await refresh()
    if (lock) busy.value = false
  }
}

// ---- 设备 ----
interface Row {
  id: string // 种类/编号
  name: string
  port: string
  params: string
  state: string
  bad: boolean
  why?: string // 悬停时的完整说明
  forward: RemoteForwardConfig
  listening: boolean
  com: string
  off?: boolean // 现在用不了
  gone?: boolean // 远端已经没有，本机还留着端口
}
const rows = computed<Row[]>(() => {
  const r = remote.value
  if (!r) return []
  const devices = r.info?.devices ?? []
  const list: Row[] = devices.map((d) => {
    const f = r.forwards.find((x) => x.target === 'serial' && x.device === d.id)
    const problem = f?.problem ?? f?.virtualProblem
    const code = codeText(d.code)
    const off = codeOff(d.code) // 拔掉时可能仍连着、等它插回，先说明用不了
    return {
      id: 'serial/' + d.id,
      name: d.name || portName(d.port) || d.id,
      port: portName(d.port),
      params: d.params ?? '',
      off,
      state: r.state !== 'online' ? '' : off ? code : problem ? (problem.code === 'link.BUSY' ? m('serial.busy') : payloadText(problem)) : f?.clients || f?.virtualOpen ? m('serial.used') : code || (d.user ? m('serial.usedBy', { name: d.user }) : m('serial.idle')),
      bad: !!problem && !off,
      why: off ? '' : problem && !(d.user && problem.code === 'link.BUSY') ? payloadText(problem) : d.user ? m('serial.usedBy', { name: d.user }) : '',
      forward: f ?? { target: 'serial', device: d.id, name: d.name, port: 0, form: 'control', enabled: false },
      listening: !!f?.listening,
      com: f?.virtualPort ?? '',
    }
  })
  const targets = r.info?.forwards ?? []
  for (const d of targets) {
    const f = r.forwards.find((x) => x.target === 'forward' && x.device === d.id)
    const code = codeText(d.code)
    const used = f?.clients ? m('forward.connections', { count: f.clients }) : ''
    list.push({
      id: 'forward/' + d.id,
      name: d.name || d.target,
      port: d.target,
      params: '',
      state: r.state !== 'online' ? '' : f?.problem ? payloadText(f.problem) : used || code || m('serial.idle'),
      bad: !!f?.problem,
      off: codeOff(d.code),
      forward: f ?? { target: 'forward', device: d.id, name: d.name, port: 0, form: d.protocol, enabled: false },
      listening: !!f?.listening,
      com: '',
    })
  }
  const usb = r.info?.usb ?? []
  for (const d of usb) {
    const f = r.forwards.find((x) => x.target === 'usb' && x.device === d.id)
    const mine = !!f?.virtualOpen
    const problem = mine ? undefined : f?.virtualProblem
    list.push({
      id: 'usb/' + d.id,
      name: d.name,
      port: d.device,
      params: '',
      state: r.state !== 'online' ? '' : mine ? m('serial.used') : codeOff(d.code) ? codeText(d.code) : problem ? payloadText(problem) : codeText(d.code) || m('serial.idle'),
      bad: !!problem && !codeOff(d.code),
      off: !mine && codeOff(d.code),
      forward: f ?? { target: 'usb', device: d.id, name: d.name, port: 0, form: 'usbip', enabled: false },
      listening: false,
      com: '',
    })
  }
  // 远端已经没有、但本机还留着端口的
  for (const f of r.forwards) {
    if (f.target === 'web' || { serial: devices, forward: targets, usb }[f.target].some((d) => d.id === f.device)) continue
    list.push({ gone: true, off: true, id: f.target + '/' + f.device, name: f.name || f.device || '', port: '', params: '', state: r.info ? payloadText({ code: 'link.DEVICE_NOT_FOUND' }) : m('remote.offline'), bad: false, forward: f, listening: f.listening, com: f.virtualPort ?? '' })
  }
  return list
})
const forwardOf = (row: Row, change: Partial<RemoteForwardConfig>): RemoteForwardConfig => {
  const { target, device, port, form, enabled, virtual } = row.forward
  return { target, device, port, form, enabled, virtual, name: row.name, ...change }
}
// 转发与 USB 设备的编号不会重用，远端已删除的关掉后不必留着
const setForward = (row: Row, change: Partial<RemoteForwardConfig>) =>
  run(() => (row.gone && (row.forward.target === 'forward' ? change.enabled === false : row.forward.target === 'usb') ? api.deleteForward(props.id, row.forward.target, row.forward.device) : api.setForward(props.id, forwardOf(row, change))), false)

// 没有驱动时先问要不要装
const driver = computed(() => status.value?.virtualSerial)
async function setVirtual(row: Row, on: boolean) {
  const ready = row.forward.target === 'usb' ? status.value?.usbUse.installed : driver.value?.installed
  if (on && !ready && !(await installDriver('usbip-install'))) {
    undo.value++
    return
  }
  await setForward(row, { virtual: on })
}

const editing = ref<{ id: string; port: string } | null>(null)
async function savePort(row: Row) {
  const e = editing.value
  editing.value = null
  const port = Number(e?.port)
  if (e && port && port !== row.forward.port) await setForward(row, { port })
}
const columns = computed<Column<Row>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '24%', text: (r) => r.name },
  { key: 'port', title: m('ui.location'), width: '15%', wide: 'xl', text: (r) => r.port },
  { key: 'params', title: m('serial.params'), width: '12%', wide: 'xl', text: (r) => r.params },
  { key: 'state', title: m('ui.state'), text: (r) => r.why || r.state },
  { key: 'form', title: m('serial.protocol'), width: '104px' },
  { key: 'local', title: m('remote.localPort'), width: '176px', label: m('remote.localPort'), text: (r) => (r.listening ? `127.0.0.1:${r.forward.port}` : ' ') },
  ...(driver.value?.supported || status.value?.usbUse.supported ? [{ key: 'virtual', title: m('virtual.device'), width: '132px', label: m('virtual.device'), text: (r: Row) => r.com || ' ' }] : []),
])

async function openAdmin() {
  // 先开窗口再等端口：等待之后再开会被浏览器当成弹出窗口拦下
  const win = window.open('', '_blank')
  const old = remote.value?.forwards.find((f) => f.target === 'web')
  let port = 0
  const ok = await run(async () => {
    port = (await api.setForward(props.id, { target: 'web', port: old?.port ?? 0, enabled: true })).port
  })
  const url = `http://127.0.0.1:${port}/`
  if (!ok) win?.close()
  else if (win) win.location.href = url
  else window.open(url, '_blank')
}

// ---- 设置 ----
const form = ref({ name: '', address: '', token: '' })
const reset = () => (form.value = { name: remote.value?.name ?? '', address: '', token: '' })
watch(() => [props.id, props.tab], reset, { immediate: true })
const dirty = computed(() => form.value.name.trim() !== (remote.value?.name ?? '') || !!form.value.address.trim() || !!form.value.token.trim())
async function save() {
  const f = form.value
  if (await run(() => api.updateRemote(props.id, { name: f.name.trim(), address: f.address.trim() || undefined, token: f.token.trim() || undefined }))) {
    reset()
    toast.ok(m('ui.saved'))
  }
}
async function remove() {
  const name = remote.value ? remoteName(remote.value) : ''
  if (await confirm(m('remote.delete'), m('remote.deleteText', { name }), m('ui.delete'))) await run(() => api.deleteRemote(props.id))
}
</script>

<template>
  <Page v-if="remote" :title="remoteName(remote)" :tabs="tabs">
    <template #tag><Tag :kind="tagKind[remote.state]">{{ remoteStateText(remote) }}</Tag></template>
    <template #actions>
      <Btn :disabled="!online || !isLocal || busy" :why="online ? m('request.localOnly') : m('remote.notOnline')" @click="openAdmin">{{ m('remote.openAdmin') }}</Btn>
      <Btn v-if="remote.state === 'refused'" kind="primary" :busy="busy" @click="run(() => api.retryRemote(id))">{{ m('remote.retry') }}</Btn>
      <Btn v-if="remote.enabled" :alt="m('remote.connect')" :busy="busy" @click="run(() => api.updateRemote(id, { enabled: false }))">{{ m('remote.disconnect') }}</Btn>
      <Btn v-else kind="primary" :alt="m('remote.disconnect')" :busy="busy" @click="run(() => api.updateRemote(id, { enabled: true }))">{{ m('remote.connect') }}</Btn>
    </template>

    <template v-if="tab !== 'settings'">
      <AlertBar v-if="remote.problem && !online" :kind="remote.state === 'pairing' ? 'warn' : 'err'">{{ payloadText(remote.problem) }}</AlertBar>
      <div class="split">
        <div class="mainc">
          <DataGrid :label="m('remote.devices')" :columns="columns" :rows="rows" :row-key="(r) => r.id" :off="(r) => !online || !!r.off" :to="(r) => (r.forward.target === 'serial' && r.forward.device && !r.gone ? { name: 'remote-serial', params: { id, device: r.forward.device } } : undefined)" :empty="m('ui.none')">
            <template #lead="{ row }"><Icon :name="row.forward.target as 'serial' | 'forward' | 'usb'" /></template>
            <template #state="{ row }"><span :class="{ err: row.bad }">{{ row.state }}</span></template>
            <template #form="{ row }">
              <template v-if="row.forward.target === 'forward'">{{ row.forward.form?.toUpperCase() }}</template>
              <template v-else-if="row.forward.target === 'usb'">USB</template>
              <SelectBox
                v-else
                :model-value="row.forward.form ?? 'control'"
                :label="m('serial.protocol')"
                :width="96"
                :options="[{ value: 'control', label: 'RFC2217' }, { value: 'raw', label: m('serial.rawTcp') }]"
                @update:model-value="setForward(row, { form: $event })"
              />
            </template>
            <template #local="{ row }">
              <span v-if="row.forward.target === 'usb'">–</span>
              <span v-else class="set local">
                <SwitchBox :key="undo" :model-value="row.forward.enabled" :label="m('remote.localPort') + ' ' + row.name" @update:model-value="setForward(row, { enabled: !!$event })" />
                <TextBox
                  :model-value="editing?.id === row.id ? editing.port : row.forward.port || ''"
                  type="number"
                  :label="m('remote.localPort')"
                  :width="72"
                  :placeholder="m('ui.auto')"
                  @update:model-value="editing = { id: row.id, port: String($event ?? '') }"
                  @change="savePort(row)"
                />
                <CopyButton :text="`127.0.0.1:${row.forward.port}`" :disabled="!row.listening" :why="m('ui.off')" />
              </span>
            </template>
            <template #virtual="{ row }">
              <span v-if="row.forward.target === 'forward' || (row.forward.target === 'serial' && !driver?.supported)">–</span>
              <span v-else-if="row.forward.target === 'usb'" class="set">
                <SwitchBox :key="undo" :model-value="!!row.forward.virtual" :disabled="!row.forward.virtual && !status?.usbUse.supported" :why="m('usb.unsupported')" :label="m('usb.device') + ' ' + row.name" @update:model-value="setVirtual(row, !!$event)" />
              </span>
              <span v-else class="set">
                <SwitchBox :key="undo" :model-value="!!row.forward.virtual" :label="m('virtual.serial') + ' ' + row.name" @update:model-value="setVirtual(row, !!$event)" />
                <span class="clip">{{ virtualName(row.com) || (row.forward.virtual && !row.bad ? m('virtual.creating') : '') }}</span>
                <CopyButton :text="row.com" :disabled="!row.com" :why="m('ui.off')" />
              </span>
            </template>
          </DataGrid>
        </div>
        <aside class="info">
          <Facts :title="m('remote.connection')">
            <Fact :label="m('channel.channel')" :value="channelNames[remote.channel]()" />
            <Fact :label="m('channel.fingerprint')" :value="remote.key" />
            <Fact :label="m('channel.path')" :value="online ? pathText(remote.path.addr, remote.path.relay) : ''" />
            <Fact :label="m('ui.latency')" :value="online && remote.rttMs ? `${Math.max(1, Math.round(remote.rttMs))} ms` : ''" />
            <Fact :label="m('ui.duration')" :value="online ? sinceText(remote.since) : ''" />
          </Facts>
          <Facts :title="m('remote.remote')">
            <Fact :label="m('remote.address')" :value="remote.address" />
            <Fact :label="m('remote.computer')" :value="remote.info?.name" />
            <Fact :label="m('ui.version')" :value="remote.info?.version" />
            <Fact :label="m('ui.system')" :value="systemName(remote.info?.os)" />
          </Facts>
        </aside>
      </div>
    </template>
    <template v-else>
      <Group :title="m('remote.remote')">
        <Field :label="m('ui.name')"><TextBox v-model="form.name" :placeholder="remote.info?.name" /></Field>
        <Field :label="m('remote.address')"><TextBox v-model="form.address" :width="420" mono :placeholder="remote.address" /></Field>
        <Field :label="m('remote.token')"><TextBox v-model="form.token" type="password" :width="420" :placeholder="remote.hasToken ? '••••••••' : m('ui.notSet')" autocomplete="new-password" /></Field>
      </Group>
      <RemoteUpdate :remote="remote" />
      <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="reset"><Btn kind="danger" @click="remove">{{ m('remote.delete') }}</Btn></SaveBar>
    </template>
  </Page>
</template>

<style scoped>
.local {
  gap: 6px;
}
.set {
  min-height: 28px;
}
</style>
