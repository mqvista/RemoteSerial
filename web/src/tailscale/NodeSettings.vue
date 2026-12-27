<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SaveBar from '@/ui/SaveBar.vue'
import Seg from '@/ui/Seg.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { Config, TailscaleSnapshot } from '@/api'
import { refresh, status } from '@/stores/status'
import { tailscaleStateText } from '@/stores/devices'
import { m } from '@/i18n/msg'

const props = defineProps<{ snap: TailscaleSnapshot }>()
const system = computed(() => props.snap.backend === 'system')
const isLocal = computed(() => status.value?.source === 'local')
const openWrt = computed(() => status.value?.platform === 'openwrt')
const stopped = computed(() => ['NotConfigured', 'Stopped', 'Error', 'NeedsLogin'].includes(props.snap.state))
const whyNode = computed(() => (system.value ? m('tailscale.managedElsewhere') : m('tailscale.stopFirst')))
const nodeFixed = computed(() => system.value || !stopped.value)

const started = computed(() => ['Running', 'Starting', 'NeedsMachineAuth'].includes(props.snap.state))

const empty = { hostname: '', controlURL: '', tags: '', udpPort: 0 as number | string, webPort: 80 as number | string }
const form = ref({ ...empty })
const saved = ref({ ...empty })
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(saved.value))
const busy = ref(false)
const restart = ref(false)

function fill(c: Config) {
  const t = c.tailscale
  saved.value = { hostname: t.hostname, controlURL: t.controlURL, tags: (t.tags ?? []).join(', '), udpPort: t.udpPort, webPort: t.webPort }
  form.value = { ...saved.value }
}
onMounted(async () => {
  try {
    fill(await api.settings())
  } catch (e) {
    toast.fail(e)
  }
})
async function run(fn: () => Promise<unknown>) {
  busy.value = true
  try {
    await fn()
    await refresh()
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
const save = () =>
  run(async () => {
    const f = form.value
    const node = nodeFixed.value ? {} : { hostname: f.hostname.trim(), controlURL: f.controlURL.trim(), tags: f.tags.split(/[,，;\s]+/).filter(Boolean) }
    // OpenWrt 上 tailnet 侧与本机共用端口，在全局设置里改
    const r = await api.saveSettings({ ...node, udpPort: Number(f.udpPort) || 0, webPort: openWrt.value ? undefined : Number(f.webPort) || 0 })
    fill(r.config)
    restart.value = r.restartRequired
    toast.ok(m('ui.saved'))
  })
async function setBackend(to: string | undefined) {
  if (!to || to === props.snap.backend) return
  if (!(await confirm(m('tailscale.source'), m('tailscale.switchText'), m('tailscale.switch'), false))) return
  await run(() => api.setBackend(to as 'embedded' | 'system'))
}
async function logout() {
  if (await confirm(m('tailscale.reset'), m('tailscale.resetText'), m('tailscale.reset'))) await run(api.tailscaleLogout)
}
</script>

<template>
  <AlertBar v-if="restart">{{ m('settings.restartNeeded') }}</AlertBar>
  <Group :title="m('tailscale.node')">
    <Field :label="m('ui.state')">
      <span class="hold" :style="{ '--ch': 14 }">{{ tailscaleStateText(snap) }}</span>
      <Btn v-if="started" :alt="m('ui.start')" :busy="busy" :disabled="!isLocal || system" :why="system ? m('tailscale.managedElsewhere') : m('request.localOnly')" @click="run(api.tailscaleStop)">{{ m('ui.stop') }}</Btn>
      <Btn v-else :alt="m('ui.stop')" :busy="busy" :disabled="snap.state !== 'Stopped'" :why="tailscaleStateText(snap)" @click="run(api.tailscaleStart)">{{ m('ui.start') }}</Btn>
    </Field>
    <Field :label="m('tailscale.source')">
      <Seg
        :model-value="snap.backend"
        :disabled="!isLocal || busy"
        :why="m('request.localOnly')"
        :options="[{ value: 'system', label: m('tailscale.localFound') }, { value: 'embedded', label: m('tailscale.embedded') }]"
        @update:model-value="setBackend"
      />
    </Field>
    <Field :label="m('tailscale.nodeName')"><TextBox v-model="form.hostname" :disabled="nodeFixed" :why="whyNode" /></Field>
    <Field :label="m('tailscale.controlServer')"><TextBox v-model="form.controlURL" :placeholder="m('tailscale.official')" :disabled="nodeFixed" :why="whyNode" :width="360" /></Field>
    <Field :label="m('tailscale.tags')"><TextBox v-model="form.tags" placeholder="tag:serial-agent" :disabled="nodeFixed" :why="whyNode" :width="360" /></Field>
  </Group>
  <Group :title="m('ui.ports')">
    <Field :label="m('tailscale.udpPort')"><TextBox v-model.number="form.udpPort" type="number" :width="96" :disabled="system" :why="m('tailscale.managedElsewhere')" /></Field>
    <Field :label="m('settings.consolePort')"><TextBox v-model.number="form.webPort" type="number" :width="96" :disabled="openWrt" :why="m('settings.inSettings')" /></Field>
  </Group>
  <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="form = { ...saved }">
    <Btn kind="danger" :disabled="!snap.hasState || !isLocal || system" :why="system ? m('tailscale.logoutElsewhere') : isLocal ? m('tailscale.notConfigured') : m('request.localOnly')" @click="logout">{{ m('tailscale.reset') }}</Btn>
  </SaveBar>
</template>
