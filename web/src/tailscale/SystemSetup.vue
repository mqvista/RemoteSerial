<script setup lang="ts">
// 使用本机 Tailscale 时还差哪一步：安装、启动、服务脚本、防火墙。能代劳的给按钮，其余给命令。
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { SystemAction, SystemJob, TailscaleSnapshot } from '@/api'
import { status } from '@/stores/status'
import { m, payloadText } from '@/i18n/msg'

const props = defineProps<{ snap: TailscaleSnapshot }>()
const sys = computed(() => props.snap.system)
const step = computed<SystemAction | ''>(() => {
  if (props.snap.state === 'NotInstalled') return 'install'
  if (props.snap.state === 'NotRunning') return sys.value?.servicePackage ? 'service' : 'start'
  return sys.value?.firewallZone === false ? 'firewall' : ''
})
const texts = {
  install: () => [m('tailscale.notInstalled'), m('tailscale.install')],
  start: () => [m('tailscale.notRunning'), m('ui.start')],
  service: () => [m('tailscale.noService', { name: sys.value?.servicePackage ?? '' }), m('tailscale.install')],
  firewall: () => [m('tailscale.firewallMissing'), m('ui.add')],
}
const text = computed(() => (step.value ? texts[step.value]() : ['', '']))
const command = computed(() => {
  if (step.value === 'install') return sys.value?.installCommand ?? ''
  if (step.value === 'service') return sys.value?.serviceInstallCommand ?? ''
  if (step.value === 'start' && status.value?.platform === 'openwrt') return '/etc/init.d/tailscale enable && /etc/init.d/tailscale start'
  return ''
})
const space = computed(() => (step.value === 'install' && sys.value?.needMB && sys.value.freeMB ? m('tailscale.space', { need: sys.value.needMB, free: sys.value.freeMB }) : ''))

const job = ref<SystemJob | null>(null)
let timer: number | undefined
async function poll() {
  try {
    job.value = await api.systemJob()
  } catch {
    // 忽略
  }
  if (job.value?.running) timer = window.setTimeout(poll, 1000)
}
async function run() {
  if (!step.value) return
  try {
    job.value = await api.systemAction(step.value)
    window.clearTimeout(timer)
    timer = window.setTimeout(poll, 1000)
  } catch (e) {
    toast.fail(e)
  }
}
onMounted(poll)
onBeforeUnmount(() => window.clearTimeout(timer))
</script>

<template>
  <Group v-if="step || job?.action" :title="m('tailscale.localSetup')">
    <Field v-if="step" :label="m('ui.state')">
      {{ text[0] }}
      <Btn v-if="sys?.canManage" kind="primary" :busy="job?.running" @click="run">{{ text[1] }}</Btn>
    </Field>
    <Field v-if="space" :label="m('tailscale.storage')">{{ space }}</Field>
    <Field v-if="command" :label="m('tailscale.command')"><code class="mono">{{ command }}</code><CopyButton :text="command" /></Field>
    <Field v-if="job?.action" :label="m('ui.result')">
      <span :class="{ err: !job.running && !job.ok }">{{ job.running ? m('ui.running') : job.ok ? m('ui.done') : m('ui.failed') + (job.error ? ': ' + payloadText({ detail: job.error }) : '') }}</span>
    </Field>
    <pre v-if="job?.log" class="mono" tabindex="0">{{ job.log }}</pre>
  </Group>
</template>

<style scoped>
pre {
  max-height: 260px;
  overflow: auto;
  margin-top: 8px;
  padding: 8px;
  border-radius: 4px;
  background: var(--soft);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
