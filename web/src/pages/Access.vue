<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import Icon from '@/ui/Icon.vue'
import IconButton from '@/ui/IconButton.vue'
import Modal from '@/ui/Modal.vue'
import SectionHead from '@/ui/SectionHead.vue'
import Seg from '@/ui/Seg.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { AccessGrant, AccessSession } from '@/api'
import { refresh, status } from '@/stores/status'
import { bridgeName, channelNames, pathText } from '@/stores/devices'
import { formatWhen, sinceText } from '@/utils/format'
import { m } from '@/i18n/msg'

const route = useRoute()
const router = useRouter()
const access = computed(() => status.value?.access)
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

// ---- 新设备 ----
const allowAll = computed(() => !!access.value?.channels.open)
async function setOpen(open?: boolean) {
  if (open === undefined || open === allowAll.value) return
  if (open && !(await confirm(m('access.allowAtOnce'), m('access.openText'), m('access.allowAtOnce'), false))) return
  await run(() => api.setChannels({ open }))
}

// ---- 待批准 ----
type Pending = NonNullable<typeof access.value>['pending'][number]
const pendingColumns = computed<Column<Pending>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '24%', text: (p) => p.name },
  { key: 'kind', title: m('channel.channel'), width: '104px', text: (p) => channelNames[p.channel]() },
  { key: 'key', title: m('channel.fingerprint'), width: '120px', text: (p) => p.key },
  { key: 'time', title: m('ui.time'), wide: true, text: (p) => formatWhen(p.since) },
  { key: 'act', title: '', width: '260px', kind: 'act' },
])

// ---- 目前连接 ----
interface Live {
  id: string
  name: string
  channel: string
  using: string
  path: string
  since: string
}
// 同一台设备可以有几条连接（清单、串口、管理界面），合成一行
const live = computed<Live[]>(() => {
  const by = new Map<string, AccessSession[]>()
  for (const s of access.value?.sessions ?? []) by.set(s.id, [...(by.get(s.id) ?? []), s])
  return [...by.values()].map((all) => ({
    id: all[0].id,
    name: all[0].name,
    channel: channelNames[all[0].channel](),
    using: [...new Set(all.map(target).filter(Boolean))].join(', ') || '–',
    path: pathText(all[0].remote, all[0].relay),
    since: sinceText(all[0].since),
  }))
})
function target(s: AccessSession): string {
  if (s.target === 'web') return m('settings.console')
  if (s.target !== 'serial') return ''
  const b = status.value?.bridges.find((x) => x.id === s.device)
  return b ? bridgeName(b) : (s.device ?? '')
}
const liveColumns = computed<Column<Live>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '24%', text: (r) => r.name },
  { key: 'channel', title: m('channel.channel'), width: '104px', text: (r) => r.channel },
  { key: 'using', title: m('access.using'), text: (r) => r.using },
  { key: 'path', title: m('channel.path'), width: '14%', wide: true, text: (r) => r.path },
  { key: 'since', title: m('ui.duration'), width: '96px', wide: true, text: (r) => r.since },
  { key: 'act', title: '', width: '120px', kind: 'act' },
])

// ---- 已授权 ----
const online = computed(() => new Set(access.value?.sessions.map((s) => s.id)))
const grantState = (g: AccessGrant) => (g.blocked ? m('access.blocked') : online.value.has(g.id) ? m('ui.online') : g.lastSeen ? m('ui.offline') : m('access.unused'))
const columns = computed<Column<AccessGrant>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '24%', text: (g) => g.name },
  { key: 'kind', title: m('access.credential'), width: '104px', text: (g) => (g.channel ? channelNames[g.channel]() : m('access.token')) },
  { key: 'state', title: m('ui.state'), text: grantState },
  { key: 'key', title: m('channel.fingerprint'), width: '14%', wide: true, text: (g) => g.key },
  { key: 'time', title: m('access.lastSeen'), width: '150px', wide: true, text: (g) => formatWhen(g.lastSeen) },
  { key: 'act', title: '', width: '120px', kind: 'act' },
])
async function revoke(g: AccessGrant) {
  const [title, text] = g.blocked ? [m('access.unblock'), m('access.unblockText', { name: g.name })] : [m('access.revoke'), m('access.revokeText', { name: g.name })]
  if (await confirm(title, text, title, !g.blocked)) await run(() => api.revokeGrant(g.id))
}

// ---- 令牌 ----
const naming = ref(false)
const tokenName = ref('')
const token = ref('')
function newToken() {
  tokenName.value = ''
  naming.value = true
}
async function createToken() {
  await run(async () => {
    token.value = (await api.createToken(tokenName.value.trim())).token
    naming.value = false
  })
}
watch(
  () => route.query.token,
  (v) => {
    if (v !== 'new') return
    newToken()
    void router.replace({ name: 'access' })
  },
  { immediate: true },
)

// ---- 不需批准的 Tailscale 设备 ----
const allowed = ref<string[] | null>(null)
const adding = ref(false)
const entry = ref('')
onMounted(async () => {
  try {
    allowed.value = (await api.settings()).access.allowedLogins ?? []
  } catch (e) {
    toast.fail(e)
  }
})
const saveAllowed = (list: string[]) =>
  run(async () => {
    allowed.value = (await api.saveSettings({ allowedLogins: list })).config.access.allowedLogins ?? []
  })
/** 经 tailnet 打开时，先填上自己的身份。 */
function addAllowed() {
  const id = status.value?.source === 'tailnet' ? status.value.identity : undefined
  const mine = id ? (id.tags?.[0] ?? id.loginName) : ''
  entry.value = mine && !allowed.value?.includes(mine) ? mine : ''
  adding.value = true
}
async function submitAllowed() {
  const v = entry.value.trim()
  if (v && (await saveAllowed([...new Set([...(allowed.value ?? []), v])]))) adding.value = false
}
const ALL = '*' // 代表 tailnet 的全部设备
const allowedColumns = computed<Column<string>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '36%', text: (v) => (v === ALL ? m('access.allTailnet') : v) },
  { key: 'type', title: m('access.type'), text: (v) => (v === ALL ? '–' : v.startsWith('tag:') ? m('tailscale.tag') : v.includes('@') ? m('access.account') : m('tailscale.node')) },
  { key: 'act', title: '', width: '96px', kind: 'act' },
])
</script>

<template>
  <Page :title="m('nav.access')">
    <template #actions><Btn :disabled="!access" :why="m('access.unavailable')" @click="newToken">{{ m('access.newToken') }}</Btn></template>
    <AlertBar v-if="status && !access" kind="err">{{ m('access.unavailable') }}</AlertBar>
    <template v-if="access">
      <Group :title="m('channel.incoming')">
        <Field :label="m('access.newDevices')"><Seg :model-value="allowAll" :disabled="busy" :options="[{ value: false, label: m('access.needApproval') }, { value: true, label: m('access.allowAtOnce') }]" @update:model-value="setOpen" /></Field>
      </Group>
      <SectionHead :title="m('access.pending')" :count="access.pending.length" />
      <DataGrid :label="m('access.pending')" :columns="pendingColumns" :rows="access.pending" :row-key="(p) => p.id" :empty="m('ui.none')">
        <template #lead><Icon name="pc" /></template>
        <template #act="{ row }">
          <span class="set">
            <Btn kind="primary" :disabled="busy" @click="run(() => api.decide(row.id, 'approve'))">{{ m('access.approve') }}</Btn>
            <Btn :disabled="busy" @click="run(() => api.decide(row.id, 'reject'))">{{ m('access.reject') }}</Btn>
            <Btn kind="danger" :disabled="busy" @click="run(() => api.decide(row.id, 'block'))">{{ m('access.block') }}</Btn>
          </span>
        </template>
      </DataGrid>
      <SectionHead :title="m('access.connected')" :count="live.length" />
      <DataGrid :label="m('access.connected')" :columns="liveColumns" :rows="live" :row-key="(r) => r.id" :empty="m('ui.none')">
        <template #lead><Icon name="pc" /></template>
        <template #act="{ row }">
          <span class="set"><Btn :disabled="busy" @click="run(() => api.disconnectPeer(row.id))">{{ m('remote.disconnect') }}</Btn></span>
        </template>
      </DataGrid>
      <SectionHead :title="m('access.authorized')" :count="access.grants.length" />
      <DataGrid :label="m('access.authorized')" :columns="columns" :rows="access.grants" :row-key="(g) => g.id" :off="(g) => !!g.blocked" :empty="m('ui.none')">
        <template #lead="{ row }"><Icon :name="row.kind === 'token' ? 'key' : 'pc'" /></template>
        <template #act="{ row }">
          <span class="set"><Btn :kind="row.blocked ? undefined : 'danger'" :disabled="busy" @click="revoke(row)">{{ row.blocked ? m('access.unblock') : m('access.revoke') }}</Btn></span>
        </template>
      </DataGrid>
    </template>
    <template v-if="allowed">
      <SectionHead :title="m('access.allowlist')" :count="allowed.length"><Btn :disabled="allowAll" :why="m('access.notApplied')" @click="addAllowed">{{ m('ui.add') }}</Btn></SectionHead>
      <DataGrid :label="m('access.allowlist')" :columns="allowedColumns" :rows="allowed" :row-key="(v) => v" :off="() => allowAll" :empty="m('ui.none')">
        <template #lead><Icon name="key" /></template>
        <template #act="{ row }">
          <span class="set"><IconButton icon="del" :label="m('ui.remove')" danger :disabled="busy" @click="saveAllowed(allowed!.filter((v) => v !== row))" /></span>
        </template>
      </DataGrid>
    </template>
  </Page>

  <Modal v-if="naming" :title="m('access.newToken')" @close="naming = false" @submit="createToken">
    <Field :label="m('ui.name')"><TextBox v-model="tokenName" autofocus /></Field>
    <template #actions>
      <Btn @click="naming = false">{{ m('ui.cancel') }}</Btn>
      <Btn submit kind="primary" :busy="busy" :disabled="!tokenName.trim()" :why="m('access.tokenNameRequired')">{{ m('ui.create') }}</Btn>
    </template>
  </Modal>
  <Modal v-if="token" :title="m('access.token')" :width="520" @close="token = ''" @submit="token = ''">
    <div class="set"><code class="mono token">{{ token }}</code><CopyButton :text="token" /></div>
    <p>{{ m('access.tokenOnce') }}</p>
    <template #actions><Btn submit kind="primary">{{ m('ui.close') }}</Btn></template>
  </Modal>
  <Modal v-if="adding" :title="m('access.allowlist')" @close="adding = false" @submit="submitAllowed">
    <Field :label="m('access.identity')"><TextBox v-model="entry" placeholder="tag:admin" autofocus /></Field>
    <template #actions>
      <Btn @click="adding = false">{{ m('ui.cancel') }}</Btn>
      <Btn submit kind="primary" :busy="busy" :disabled="!entry.trim()" :why="m('access.identityRequired')">{{ m('ui.add') }}</Btn>
    </template>
  </Modal>
</template>

<style scoped>
.token {
  overflow-wrap: anywhere;
}
p {
  margin-top: 8px;
}
</style>
