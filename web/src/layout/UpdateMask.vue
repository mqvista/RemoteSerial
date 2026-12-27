<script setup lang="ts">
// 升级时盖住整页：程序随时会重启，这期间的操作会丢。升级由本页、另一台电脑或命令行发起都一样。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { connected, status } from '@/stores/status'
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
const percent = computed(() => (connected.value ? status.value?.update.percent || undefined : undefined))
const show = (el: unknown) => el instanceof HTMLDialogElement && !el.open && el.showModal()
</script>

<template>
  <dialog v-if="target" :ref="show" aria-labelledby="updating" @cancel.prevent @keydown.esc.prevent>
    <p id="updating" role="status">{{ m('update.updating', { version: target }) }}</p>
    <progress :value="percent" max="100" aria-labelledby="updating" />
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
progress {
  display: block;
  width: 100%;
  height: 6px;
  margin-top: 12px;
  border: 0;
  border-radius: 3px;
  accent-color: var(--ok);
}
/* 有百分比时底色用浅灰，浏览器自带的偏黑 */
progress[value] {
  appearance: none;
  overflow: hidden;
  background: var(--hover);
}
progress[value]::-webkit-progress-bar {
  background: var(--hover);
}
progress[value]::-webkit-progress-value {
  background: var(--ok);
}
progress[value]::-moz-progress-bar {
  background: var(--ok);
}
</style>
