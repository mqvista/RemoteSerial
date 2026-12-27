<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import LinkLine from '@/ui/LinkLine.vue'
import SaveBar from '@/ui/SaveBar.vue'
import ForwardForm from '@/forward/ForwardForm.vue'
import { draftOf } from '@/forward/draft'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import { refresh, status } from '@/stores/status'
import { forwardName, forwardText, forwardUsers } from '@/stores/devices'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ id: string }>()
const router = useRouter()
const forward = computed(() => status.value?.forwards.find((f) => f.id === props.id))
watch(() => status.value && !forward.value, (gone) => gone && router.replace({ name: 'overview' }), { immediate: true })

const line = computed(() => {
  const f = forward.value
  if (!f) return null
  const users = forwardUsers(f)
  return {
    left: f.target,
    leftSub: f.protocol.toUpperCase(),
    active: f.clients > 0,
    via: f.clients ? users.channels : '',
    right: (f.clients && users.names) || forwardText(f),
    rightSub: f.clients && users.names ? forwardText(f) : '',
    problem: f.enabled && f.problem ? payloadText(f.problem) : '',
  }
})
// 直接连网络端口时填写的地址
const address = computed(() => {
  const ts = status.value?.tailscale
  return ts?.state === 'Running' && forward.value?.state === 'ready' && status.value?.access?.channels.tailscale.enabled ? `${ts.ip}:${forward.value.port}` : ''
})

// 别处改了设置时跟着更新，正在编辑的不动
const current = computed(() => draftOf(forward.value))
const draft = ref(draftOf())
const same = (a: object, b: object) => JSON.stringify(a) === JSON.stringify(b)
const dirty = computed(() => !same(draft.value, current.value))
const revert = () => (draft.value = { ...current.value })
watch(() => props.id, revert, { immediate: true })
watch(current, (now, old) => same(draft.value, old) && (draft.value = { ...now }))

const busy = ref(false)
async function run(fn: () => Promise<unknown>): Promise<boolean> {
  busy.value = true
  try {
    await fn()
    await refresh()
    return true
  } catch (e) {
    toast.fail(e)
    return false
  } finally {
    busy.value = false
  }
}
const mayInterrupt = async (label: string) => !forward.value?.clients || (await confirm(label, m('forward.interrupts', { count: forward.value.clients }), label))
async function share(enabled: boolean) {
  if (enabled || (await mayInterrupt(m('serial.stopSharing')))) await run(() => api.updateForward(props.id, { enabled }))
}
async function save() {
  const { name, target, port } = draft.value
  // 只改名称不影响连接
  if ((target !== current.value.target || port !== current.value.port) && !(await mayInterrupt(m('ui.save')))) return
  if (await run(() => api.updateForward(props.id, { name, target, port }))) {
    revert()
    toast.ok(m('ui.saved'))
  }
}
async function remove() {
  if (forward.value && (await confirm(m('forward.delete'), m('forward.deleteText', { name: forwardName(forward.value) }), m('ui.delete')))) await run(() => api.removeForward(props.id))
}
</script>

<template>
  <Page v-if="forward && line" :title="forwardName(forward)">
    <template #actions>
      <Btn v-if="forward.enabled" :alt="m('serial.startSharing')" :busy="busy" @click="share(false)">{{ m('serial.stopSharing') }}</Btn>
      <Btn v-else kind="primary" :alt="m('serial.stopSharing')" :busy="busy" @click="share(true)">{{ m('serial.startSharing') }}</Btn>
    </template>
    <template #link><LinkLine icon="forward" v-bind="line" /></template>
    <ForwardForm v-model="draft" saved>
      <template #port><CopyButton :text="address" :disabled="!address" :why="forward.enabled ? m('tailscale.offline') : m('serial.stopped')" /></template>
    </ForwardForm>
    <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="revert">
      <Btn kind="danger" :disabled="busy" @click="remove">{{ m('forward.delete') }}</Btn>
    </SaveBar>
  </Page>
</template>
