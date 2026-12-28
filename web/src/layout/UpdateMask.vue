<script setup lang="ts">
// 升级时盖住整页：程序随时会重启，这期间的操作会丢。升级由本页、另一台电脑或命令行发起都一样。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { connected, status } from '@/stores/status'
import ProgressBar from '@/ui/ProgressBar.vue'
import { m } from '@/i18n/msg'

const target = ref('') // 正在换成的版本；断线期间保留
let from = ''
let giveUp: number | undefined

watch(
  () => [status.value?.update.applying ?? '', status.value?.version ?? '', connected.value] as const,
  ([applying, version, on]) => {
    if (applying) {
      if (!target.value) from = version
      target.value = applying
      window.clearTimeout(giveUp)
      giveUp = window.setTimeout(() => (target.value = ''), 120000)
    } else if (target.value && on) {
      // 重新连上：版本变了就载入新界面，没变就是没有换成
      window.clearTimeout(giveUp)
      if (version !== from) window.location.reload()
      else target.value = ''
    }
  },
  { immediate: true },
)
onBeforeUnmount(() => window.clearTimeout(giveUp))
// 只有接收文件时有百分比；之后的两步没有，进度条来回移动
const percent = computed(() => (connected.value ? status.value?.update.percent || undefined : undefined))
const step = computed(() => (percent.value ? m('update.receiving', { percent: percent.value }) : connected.value ? m('update.replacing') : m('update.restarting')))
const show = (el: unknown) => el instanceof HTMLDialogElement && !el.open && el.showModal()
</script>

<template>
  <dialog v-if="target" :ref="show" aria-labelledby="updating" @cancel.prevent @keydown.esc.prevent>
    <p id="updating">{{ m('update.updating', { version: target }) }}</p>
    <ProgressBar class="bar" :percent="percent" :label="m('update.updating', { version: target })" :aria-valuetext="step" />
    <p class="step" role="status">{{ step }}</p>
  </dialog>
</template>

<style scoped>
dialog {
  width: 320px;
  max-width: calc(100vw - 32px);
  border: 0;
  border-radius: 8px;
  padding: 20px;
  color: var(--ink);
  outline: 0;
  box-shadow: 0 12px 40px rgb(0 0 0 / 0.22);
}
dialog::backdrop {
  background: rgb(0 0 0 / 0.35);
}
.bar {
  margin: 12px 0 8px;
}
.step {
  color: var(--dim);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
</style>
