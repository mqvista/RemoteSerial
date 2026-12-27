<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import Btn from './Btn.vue'
import IconButton from './IconButton.vue'
import Modal from './Modal.vue'
import { dismiss, question, toasts } from './feedback'
import { m } from '@/i18n/msg'

// 提示放在顶层，模态对话框打开时也看得到；每次有新提示都重新显示一次，才会排在对话框之上
const box = ref<HTMLElement>()
watch(
  () => toasts.length,
  async (n) => {
    await nextTick()
    const el = box.value
    if (!el?.isConnected) return
    if (el.matches(':popover-open')) el.hidePopover()
    if (n) el.showPopover()
  },
)
</script>

<template>
  <Modal v-if="question" :key="question.title + question.text" :title="question.title" @close="question?.answer(false)" @submit="question?.answer(true)">
    {{ question.text }}
    <template #actions>
      <Btn autofocus @click="question?.answer(false)">{{ m('ui.cancel') }}</Btn>
      <Btn submit :kind="question.danger ? 'danger' : 'primary'">{{ question.action }}</Btn>
    </template>
  </Modal>
  <div ref="box" class="toasts" popover="manual" role="status">
    <div v-for="t in toasts" :key="t.id" class="toast" :class="t.kind">
      <span>{{ t.text }}</span>
      <IconButton icon="close" :label="m('ui.close')" @click="dismiss(t.id)" />
    </div>
  </div>
</template>

<style scoped>
.toasts {
  position: fixed;
  inset: 12px 0 auto;
  margin: 0 auto;
  width: max-content;
  max-width: min(560px, calc(100vw - 32px));
  border: 0;
  padding: 4px;
  background: none;
  overflow: visible;
}
.toast {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
  padding: 4px 6px 4px 14px;
  background: #fff;
  border-radius: 6px;
  border-left: 3px solid var(--ok);
  box-shadow: 0 4px 16px rgb(0 0 0 / 0.18);
}
.toast span {
  flex: 1;
  overflow-wrap: anywhere;
}
.warn {
  border-color: #f0a020;
}
.err {
  border-color: var(--err);
  color: inherit;
}
</style>
