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
import { api } from '@/api'
import type { RemoteForwardConfig, RemoteState } from '@/api'
import { refresh, status } from '@/stores/status'
import { channelNames, pathText, portName, remoteName, remoteStateText } from '@/stores/devices'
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
async function run(fn: () => Promise<unknown>): Promise<boolean> {
  busy.value = true
  try {
    await fn()
    return true
  } catch (e) {
    toast.fail(e)
    return false
  } finally {
    await refresh()
    busy.value = false
  }
}

// ---- 设备 ----
interface Row {
  id: string
  name: string
  port: string
  params: string
  state: string
  bad: boolean
  forward: RemoteForwardConfig
  listening: boolean
}
const rows = computed<Row[]>(() => {
  const r = remote.value
  if (!r) return []
  const devices = r.info?.devices ?? []
  const list: Row[] = devices.map((d) => {
    const f = r.forwards.find((x) => x.target === 'serial' && x.device === d.id)
    const code = d.code === 'DEVICE_STOPPED' ? m('serial.stopped') : d.code ? payloadText({ code: `link.${d.code}` }) : ''
    return {
      id: d.id,
      name: d.name || d.id,
      port: portName(d.port),
      params: d.params ?? '',
      state: r.state !== 'online' ? '' : f?.problem ? payloadText(f.problem) : f?.clients ? m('serial.used') : code || (d.user ? m('serial.usedBy', { name: d.user }) : m('serial.idle')),
      bad: !!f?.problem,
      forward: f ?? { target: 'serial', device: d.id, name: d.name, port: 0, form: 'control', enabled: false },
      listening: !!f?.listening,
    }
  })
  // 远端已经没有、但本机还留着端口的
  for (const f of r.forwards) {
    if (f.target !== 'serial' || devices.some((d) => d.id === f.device)) continue
    list.push({ id: f.device ?? '', name: f.name || f.device || '', port: '', params: '', state: r.info ? payloadText({ code: 'link.DEVICE_NOT_FOUND' }) : m('remote.offline'), bad: false, forward: f, listening: f.listening })
  }
  return list
})
const forwardOf = (row: Row, change: Partial<RemoteForwardConfig>): RemoteForwardConfig => {
  const { target, device, port, form, enabled } = row.forward
  return { target, device, port, form, enabled, name: row.name, ...change }
}
const setForward = (row: Row, change: Partial<RemoteForwardConfig>) => run(() => api.setForward(props.id, forwardOf(row, change)))

const editing = ref<{ id: string; port: string } | null>(null)
async function savePort(row: Row) {
  const e = editing.value
  editing.value = null
  const port = Number(e?.port)
  if (e && port && port !== row.forward.port) await setForward(row, { port })
}
const columns = computed<Column<Row>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '22%', text: (r) => r.name },
  { key: 'port', title: m('ui.location'), width: '10%', text: (r) => r.port },
  { key: 'params', title: m('serial.params'), width: '12%', wide: true, text: (r) => r.params },
  { key: 'state', title: m('ui.state'), text: (r) => r.state },
  { key: 'form', title: m('serial.protocol'), width: '108px' },
  { key: 'local', title: m('remote.localPort'), width: '122px' },
  { key: 'act', title: m('ui.enabled'), width: '72px', kind: 'act', corner: true },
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
      <Btn v-if="remote.enabled" :busy="busy" @click="run(() => api.updateRemote(id, { enabled: false }))">{{ m('remote.disconnect') }}</Btn>
      <Btn v-else kind="primary" :busy="busy" @click="run(() => api.updateRemote(id, { enabled: true }))">{{ m('remote.connect') }}</Btn>
    </template>

    <template v-if="tab !== 'settings'">
      <AlertBar v-if="remote.problem && !online" :kind="remote.state === 'pairing' ? 'warn' : 'err'">{{ payloadText(remote.problem) }}</AlertBar>
      <div class="split">
        <div class="mainc">
          <DataGrid :label="m('remote.devices')" :columns="columns" :rows="rows" :row-key="(r) => r.id" :off="() => !online" :empty="m('ui.none')">
            <template #lead><Icon name="serial" /></template>
            <template #state="{ row }"><span :class="{ err: row.bad }">{{ row.state }}</span></template>
            <template #form="{ row }">
              <SelectBox
                :model-value="row.forward.form ?? 'control'"
                :label="m('serial.protocol')"
                :width="100"
                :options="[{ value: 'control', label: 'RFC2217' }, { value: 'raw', label: m('serial.rawTcp') }]"
                @update:model-value="setForward(row, { form: $event })"
              />
            </template>
            <template #local="{ row }">
              <span class="set local">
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
            <template #act="{ row }">
              <span class="set"><SwitchBox :model-value="row.forward.enabled" :label="m('ui.enabled') + ' ' + row.name" @update:model-value="setForward(row, { enabled: !!$event })" /></span>
            </template>
          </DataGrid>
        </div>
        <aside class="info">
          <Facts :title="m('remote.connection')">
            <Fact :label="m('channel.channel')" :value="channelNames[remote.channel]()" />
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
      <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="reset"><Btn kind="danger" @click="remove">{{ m('remote.delete') }}</Btn></SaveBar>
    </template>
  </Page>
</template>

<style scoped>
.local {
  gap: 2px;
}
</style>
