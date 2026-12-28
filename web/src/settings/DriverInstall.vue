<script setup lang="ts">
// 安装驱动或组件的对话框：确认、下载进度、失败后重试都在这一个里，随时可以改用浏览器下载。
import { computed } from 'vue'
import Btn from '@/ui/Btn.vue'
import Modal from '@/ui/Modal.vue'
import ProgressBar from '@/ui/ProgressBar.vue'
import { status } from '@/stores/status'
import { formatBytes } from '@/utils/format'
import { m } from '@/i18n/msg'
import { driverDialog as dialog, driverBrowser, driverClose, driverStart, driverState } from './deploy'

const share = computed(() => dialog.value?.action === 'usbipd-install')
const title = computed(() => (share.value ? m('usb.shareTool') : m('virtual.driver')))
const text = computed(() => (share.value ? m('usb.shareToolText') : status.value?.virtualSerial.optional ? m('virtual.installApp') : m('virtual.installText')))
const running = computed(() => dialog.value?.phase === 'running')
const now = computed(() => (running.value && dialog.value ? driverState(dialog.value.action)?.installing : undefined))
const percent = computed(() => (now.value?.total && !now.value.installing ? Math.min(100, Math.round((now.value.received / now.value.total) * 100)) : undefined))
const step = computed(() => {
  const n = now.value
  if (dialog.value?.phase === 'failed') return dialog.value.problem
  if (!running.value) return ''
  if (n?.installing) return m('virtual.installing')
  if (!n?.received) return m('update.downloading')
  return n.total ? `${formatBytes(n.received)} / ${formatBytes(n.total)}` : formatBytes(n.received)
})
const local = computed(() => status.value?.source === 'local')
</script>

<template>
  <Modal v-if="dialog" :title="title" :width="440" :locked="!!now?.installing" @close="driverClose" @submit="driverStart">
    <p>{{ text }}</p>
    <div class="state">
      <ProgressBar v-if="running" :percent="percent" :label="title" />
      <p :class="{ err: dialog.phase === 'failed' }" role="status">{{ step }}</p>
    </div>
    <template #actions>
      <Btn class="browser" :disabled="!local || now?.installing" :why="local ? m('virtual.installing') : m('request.localOnly')" @click="driverBrowser">{{ m('virtual.browserDownload') }}</Btn>
      <Btn autofocus :disabled="now?.installing" :why="m('virtual.installing')" @click="driverClose">{{ dialog.phase === 'failed' ? m('ui.close') : m('ui.cancel') }}</Btn>
      <Btn submit kind="primary" :busy="running" :alt="m('ui.install')">{{ dialog.phase === 'failed' ? m('remote.retry') : m('ui.install') }}</Btn>
    </template>
  </Modal>
</template>

<style scoped>
.state {
  min-height: 34px;
  margin-top: 12px;
}
.state p {
  margin-top: 6px;
  color: var(--dim);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.state p.err {
  color: var(--err);
}
.browser {
  margin-right: auto;
}
</style>
