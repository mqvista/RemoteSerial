<script setup lang="ts">
// 升级远端的 rsagent（R-012）。传送、重启与确认都由本机程序在后台做，离开本页不影响。
import { computed, ref } from 'vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { RemoteStatus } from '@/api'
import { refresh, status } from '@/stores/status'
import { remoteName } from '@/stores/devices'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ remote: RemoteStatus }>()
const busy = ref(false)
async function run(fn: () => Promise<unknown>) {
  busy.value = true
  try {
    await fn()
  } catch (e) {
    toast.fail(e)
  } finally {
    await refresh()
    busy.value = false
  }
}

const job = computed(() => props.remote.update)
const active = computed(() => ['preparing', 'sending', 'confirming'].includes(job.value?.phase ?? ''))
const latest = computed(() => props.remote.updateTo || (status.value?.update.latest ? m('update.upToDate') : m('update.notChecked')))
const why = computed(() => {
  if (props.remote.state !== 'online') return m('remote.notOnline')
  if (!props.remote.info?.update) return m('update.tooOld')
  return props.remote.info.update === 'blocked' ? m('update.needsPerson') : ''
})
const state = computed(() => {
  const j = job.value
  switch (j?.phase) {
    case 'preparing':
      return m('update.preparing')
    case 'sending':
      return m('update.sending', { percent: j.total ? Math.min(100, Math.floor(((j.sent ?? 0) / j.total) * 100)) : 0 })
    case 'confirming':
      return m('update.confirming')
    case 'done':
      return m('ui.done')
    case 'failed':
      return j.problem ? payloadText(j.problem) : m('ui.failed')
  }
  return '–'
})

async function start() {
  const name = remoteName(props.remote)
  const text = props.remote.info?.update === 'package' ? m('update.remotePackageText', { name }) : m('update.remoteText', { name })
  if (await confirm(m('update.remoteTo', { version: props.remote.updateTo ?? '' }), text, m('update.installAction'), false)) await run(() => api.startRemoteUpdate(props.remote.id))
}
</script>

<template>
  <Group :title="m('update.update')">
    <Field :label="m('update.current')">{{ remote.info?.version || '–' }}</Field>
    <Field :label="m('update.latest')">
      <span>{{ latest }}</span>
      <Btn v-if="remote.updateTo" kind="primary" :busy="busy || active" :disabled="!!why" :why="why" @click="start">{{ m('update.remoteTo', { version: remote.updateTo }) }}</Btn>
      <Btn v-else :busy="busy" @click="run(api.updateCheck)">{{ m('update.check') }}</Btn>
    </Field>
    <Field :label="m('ui.state')"><span :class="{ err: job?.phase === 'failed' }">{{ state }}</span></Field>
  </Group>
</template>
