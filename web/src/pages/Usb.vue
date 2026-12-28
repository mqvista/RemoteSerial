<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import LinkLine from '@/ui/LinkLine.vue'
import SaveBar from '@/ui/SaveBar.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import { refresh, status } from '@/stores/status'
import { usbUse } from '@/stores/devices'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ id: string }>()
const router = useRouter()
const usb = computed(() => status.value?.usb.find((u) => u.id === props.id))
watch(() => status.value && !usb.value, (gone) => gone && router.replace({ name: 'overview' }), { immediate: true })

const line = computed(() => {
  const u = usb.value
  if (!u) return null
  const use = usbUse(u)
  return { left: `${u.vid}:${u.pid}`, leftSub: u.bus, active: u.state === 'used', via: use.channel, right: use.user || use.text, rightSub: use.user ? use.text : '', problem: u.enabled && u.problem ? payloadText(u.problem) : '' }
})

const name = ref('')
const revert = () => (name.value = usb.value?.name ?? '')
const dirty = computed(() => name.value.trim() !== (usb.value?.name ?? ''))
watch(() => props.id, revert, { immediate: true })
watch(() => usb.value?.name, (_, old) => name.value === (old ?? '') && revert())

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
async function share(enabled: boolean) {
  const label = m('serial.stopSharing')
  if (enabled || usb.value?.state !== 'used' || (await confirm(label, m('usb.interrupts'), label))) await run(() => api.updateUsb(props.id, { enabled }))
}
async function save() {
  if (await run(() => api.updateUsb(props.id, { name: name.value }))) {
    revert()
    toast.ok(m('ui.saved'))
  }
}
async function remove() {
  if (usb.value && (await confirm(m('usb.delete'), m('usb.deleteText', { name: usb.value.name }), m('ui.delete')))) await run(() => api.removeUsb(props.id))
}
</script>

<template>
  <Page v-if="usb && line" :title="usb.name">
    <template #actions>
      <Btn v-if="usb.enabled" :alt="m('serial.startSharing')" :busy="busy" @click="share(false)">{{ m('serial.stopSharing') }}</Btn>
      <Btn v-else kind="primary" :alt="m('serial.stopSharing')" :busy="busy" @click="share(true)">{{ m('serial.startSharing') }}</Btn>
    </template>
    <template #link><LinkLine icon="usb" v-bind="line" /></template>
    <Group :title="m('usb.device')">
      <Field :label="m('ui.name')"><TextBox v-model="name" /></Field>
      <Field :label="m('usb.serialNumber')"><span>{{ usb.serial || '–' }}</span></Field>
    </Group>
    <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="revert">
      <Btn kind="danger" :disabled="busy" @click="remove">{{ m('usb.delete') }}</Btn>
    </SaveBar>
  </Page>
</template>
