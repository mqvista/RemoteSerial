<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import Field from '@/ui/Field.vue'
import Icon from '@/ui/Icon.vue'
import IconButton from '@/ui/IconButton.vue'
import Modal from '@/ui/Modal.vue'
import SectionHead from '@/ui/SectionHead.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { AccessSession } from '@/api'
import { refresh, status } from '@/stores/status'
import { channelNames, pathText } from '@/stores/devices'
import { formatWhen, listText, sinceText } from '@/utils/format'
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

// ---- 待批准 ----
type Pending = NonNullable<typeof access.value>['pending'][number]
const pendingColumns = computed<Column<Pending>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '24%', text: (p) => p.name },
  { key: 'kind', title: m('access.credential'), width: '104px', text: () => 'Tailcat' },
  { key: 'key', title: m('channel.fingerprint'), width: '120px', text: (p) => p.key },
  { key: 'time', title: m('ui.time'), wide: true, text: (p) => formatWhen(p.since) },
  { key: 'act', title: '', width: '260px', kind: 'act' },
])

// ---- 已授权与正在连接 ----
interface Row {
  id: string
  name: string
  icon: 'pc' | 'key'
  kind: string
  key: string
  time: string
  state: string
  online: boolean
  grant: boolean
  blocked: boolean
}
const rows = computed<Row[]>(() => {
  const a = access.value
  if (!a) return []
  // 同一台可以有几条连接（清单、串口、管理界面），合成一行
  const live = new Map<string, AccessSession>()
  for (const s of a.sessions) if (!live.has(s.id)) live.set(s.id, s)
  const online = (s?: AccessSession) => (s ? listText(m('ui.online'), pathText(s.remote, s.relay), sinceText(s.since)) : '')
  const list = a.grants.map((g): Row => {
    const s = live.get(g.id)
    live.delete(g.id)
    return {
      id: g.id,
      name: g.name,
      icon: g.kind === 'token' ? 'key' : 'pc',
      kind: g.kind === 'token' ? m('access.token') : 'Tailcat',
      key: g.key ?? '',
      time: formatWhen(g.lastSeen || g.created),
      state: g.blocked ? m('access.blocked') : online(s) || (g.lastSeen ? m('ui.offline') : m('access.unused')),
      online: !!s,
      grant: true,
      blocked: !!g.blocked,
    }
  })
  for (const s of live.values()) list.push({ id: s.id, name: s.name, icon: 'pc', kind: channelNames[s.channel](), key: '', time: formatWhen(s.since), state: online(s), online: true, grant: false, blocked: false })
  return list
})
const columns = computed<Column<Row>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '24%', text: (r) => r.name },
  { key: 'kind', title: m('access.credential'), width: '104px', text: (r) => r.kind },
  { key: 'key', title: m('channel.fingerprint'), width: '120px', wide: true, text: (r) => r.key },
  { key: 'time', title: m('access.lastSeen'), width: '14%', wide: true, text: (r) => r.time },
  { key: 'state', title: m('ui.state'), text: (r) => r.state },
  { key: 'act', title: '', width: '190px', kind: 'act' },
])
async function revoke(r: Row) {
  const [title, text] = r.blocked ? [m('access.unblock'), m('access.unblockText', { name: r.name })] : [m('access.revoke'), m('access.revokeText', { name: r.name })]
  if (await confirm(title, text, title, !r.blocked)) await run(() => api.revokeGrant(r.id))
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

// ---- Tailscale 白名单 ----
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
/** 经 tailnet 打开时，先填上自己的身份，免得加了别人把自己挡在外面。 */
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
const allowedColumns = computed<Column<string>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '36%', text: (v) => v },
  { key: 'type', title: m('access.type'), text: (v) => (v.startsWith('tag:') ? m('tailscale.tag') : v.includes('@') ? m('access.account') : m('tailscale.node')) },
  { key: 'act', title: '', width: '96px', kind: 'act' },
])
</script>

<template>
  <Page :title="m('nav.access')">
    <template #actions><Btn :disabled="!access" :why="m('access.unavailable')" @click="newToken">{{ m('access.newToken') }}</Btn></template>
    <AlertBar v-if="status && !access" kind="err">{{ m('access.unavailable') }}</AlertBar>
    <template v-if="access">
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
      <SectionHead :title="m('access.authorized')" :count="rows.length" />
      <DataGrid :label="m('access.authorized')" :columns="columns" :rows="rows" :row-key="(r) => r.id" :off="(r) => r.blocked" :empty="m('ui.none')">
        <template #lead="{ row }"><Icon :name="row.icon" /></template>
        <template #act="{ row }">
          <span class="set">
            <Btn :disabled="!row.online || busy" :why="m('ui.offline')" @click="run(() => api.disconnectPeer(row.id))">{{ m('remote.disconnect') }}</Btn>
            <Btn :kind="row.blocked ? undefined : 'danger'" :disabled="!row.grant || busy" :why="m('access.noGrant')" @click="revoke(row)">{{ row.blocked ? m('access.unblock') : m('access.revoke') }}</Btn>
          </span>
        </template>
      </DataGrid>
    </template>
    <template v-if="allowed">
      <SectionHead :title="m('access.allowlist')" :count="allowed.length"><Btn @click="addAllowed">{{ m('ui.add') }}</Btn></SectionHead>
      <DataGrid :label="m('access.allowlist')" :columns="allowedColumns" :rows="allowed" :row-key="(v) => v" :empty="m('access.everyone')">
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
