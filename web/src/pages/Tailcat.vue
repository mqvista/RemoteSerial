<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SaveBar from '@/ui/SaveBar.vue'
import Seg from '@/ui/Seg.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import Tag from '@/ui/Tag.vue'
import TextBox from '@/ui/TextBox.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import { refresh, status } from '@/stores/status'
import { channelLight, channelStateText, channelUsers } from '@/stores/devices'
import { m } from '@/i18n/msg'

const access = computed(() => status.value?.access)
const state = computed(() => access.value?.tailcat)
const online = computed(() => state.value?.state === 'online')
const current = computed(() => {
  const c = access.value?.channels.tailcat
  return { enabled: !!c?.enabled, open: !!c?.open, derpMapURL: c?.derpMapURL ?? '' }
})
const form = ref({ ...current.value })
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(current.value))
const revert = () => (form.value = { ...current.value })
// 别处改了设置时跟着更新，正在编辑的不动
watch(current, (now, old) => JSON.stringify(form.value) === JSON.stringify(old) && (form.value = { ...now }))

const busy = ref(false)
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
    await api.setChannels({ tailcat: { ...form.value, derpMapURL: form.value.derpMapURL.trim() } })
    toast.ok(m('ui.saved'))
  })
async function reset() {
  if (await confirm(m('tailcat.reset'), m('tailcat.resetText', { count: channelUsers('tailcat') }), m('tailcat.reset'))) await run(api.resetTailcat)
}
const loadAddress = async () => (await api.channelAddress('tailcat')).addresses[0] ?? ''
</script>

<template>
  <Page title="Tailcat">
    <template #tag><Tag v-if="state" :kind="channelLight(state.state) === 'on' ? 'ok' : state.state === 'error' ? 'err' : ''">{{ channelStateText(state.state) }}</Tag></template>
    <AlertBar v-if="status && !access" kind="err">{{ m('access.unavailable') }}</AlertBar>
    <template v-if="access && state">
      <AlertBar v-if="state.state === 'error'" kind="err">{{ state.detail }}</AlertBar>
      <Group :title="m('channel.incoming')">
        <Field :label="m('channel.allow')"><SwitchBox v-model="form.enabled" /></Field>
        <Field :label="m('channel.newDevices')"><Seg v-model="form.open" :options="[{ value: false, label: m('channel.needApproval') }, { value: true, label: m('channel.allowAtOnce') }]" /></Field>
      </Group>
      <Group :title="m('channel.localAddress')">
        <Field :label="m('ui.address')">
          <span class="dim">tc••••••••</span>
          <CopyButton :load="loadAddress" :disabled="!online" :why="channelStateText(state.state)" />
          <Btn kind="danger" :disabled="!online || busy" :why="channelStateText(state.state)" @click="reset">{{ m('tailcat.reset') }}</Btn>
        </Field>
        <Field :label="m('channel.fingerprint')"><span class="mono">{{ state.key || '–' }}</span></Field>
      </Group>
      <Group :title="m('channel.relays')">
        <Field :label="m('tailcat.region')">{{ state.region || '–' }}</Field>
        <Field label="DERP map"><TextBox v-model="form.derpMapURL" :width="360" :placeholder="m('ui.default')" /></Field>
      </Group>
      <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="revert" />
    </template>
  </Page>
</template>
