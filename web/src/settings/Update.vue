<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { UpdateStatus } from '@/api'
import { status } from '@/stores/status'
import { formatBytes, formatWhen, listText } from '@/utils/format'
import { expectRestart } from './deploy'
import { m, payloadText } from '@/i18n/msg'

const autoCheck = defineModel<boolean>('autoCheck')
const url = defineModel<string>('url')
const upd = ref<UpdateStatus | null>(null)
const busy = ref(false)
let timer: number | undefined

async function load() {
  try {
    upd.value = await api.updateStatus()
  } catch {
    // 正在换进程
  }
  window.clearTimeout(timer)
  if (upd.value?.downloading || upd.value?.checking) timer = window.setTimeout(load, 1000)
}
onMounted(load)
onBeforeUnmount(() => window.clearTimeout(timer))
watch(() => status.value?.update, load, { deep: true })

async function run(fn: () => Promise<UpdateStatus | void>) {
  busy.value = true
  try {
    const r = await fn()
    if (r) upd.value = r
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
    void load()
  }
}
const ready = computed(() => (upd.value?.downloading ? undefined : upd.value?.downloaded))
const canDownload = computed(() => !!upd.value?.available && !upd.value.downloading && upd.value.downloaded?.version !== upd.value.latest?.version)
const percent = computed(() => (upd.value?.total ? Math.min(100, Math.round((upd.value.received / upd.value.total) * 100)) : 0))
const latestText = computed(() => {
  const u = upd.value
  if (!u?.latest) return m('update.notChecked')
  return listText(u.latest.version, u.available ? u.latest.size > 0 && formatBytes(u.latest.size) : m('update.upToDate'))
})
async function apply() {
  const v = ready.value?.version ?? ''
  if (!(await confirm(m('update.install', { version: v }), m('deploy.interrupts'), m('update.installAction'), false))) return
  await run(async () => {
    const r = await api.updateApply()
    if (r.restarting === false) toast.warn(m('settings.restartNeeded'))
    else expectRestart(true, 90000)
  })
}
</script>

<template>
  <Group id="update" :title="m('update.update')">
    <Field :label="m('update.current')">{{ status?.version }}</Field>
    <Field :label="m('update.latest')">
      <span>{{ latestText }}</span>
      <Btn :busy="busy || upd?.checking" @click="run(api.updateCheck)">{{ m('update.check') }}</Btn>
      <Btn v-if="canDownload" kind="primary" :busy="busy" @click="run(api.updateDownload)">{{ m('ui.download') }}</Btn>
      <template v-if="upd?.downloading">
        <progress :value="percent" max="100" :aria-label="m('update.downloading')" />
        <span class="hold" :style="{ '--ch': 5 }">{{ percent }}%</span>
        <Btn @click="run(api.updateCancel)">{{ m('ui.cancel') }}</Btn>
      </template>
      <template v-if="ready">
        <Btn kind="primary" :busy="busy || upd?.installing" @click="apply">{{ m('update.install', { version: ready.version }) }}</Btn>
        <Btn :disabled="busy" @click="run(api.updateClear)">{{ m('update.discard') }}</Btn>
      </template>
    </Field>
    <Field :label="m('update.lastCheck')">
      <span v-if="upd?.problem" class="err">{{ payloadText(upd.problem) }}</span>
      <span v-else>{{ formatWhen(upd?.lastCheck) || '–' }}</span>
    </Field>
    <Field v-if="upd?.available && upd.latest?.notes" :label="m('update.notes')"><pre tabindex="0">{{ upd.latest.notes }}</pre></Field>
    <Field v-if="upd?.packageManager" :label="m('update.command')"><code class="mono">{{ upd.upgradeCommand }}</code><CopyButton :text="upd.upgradeCommand" /></Field>
    <Field :label="m('update.auto')"><SwitchBox v-model="autoCheck" /></Field>
    <Field :label="m('update.manifest')"><TextBox v-model="url" :width="420" placeholder="https://" /></Field>
  </Group>
</template>

<style scoped>
pre {
  font: inherit;
  max-height: 200px;
  max-width: 640px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
progress {
  width: 120px;
  accent-color: var(--ok);
}
</style>
