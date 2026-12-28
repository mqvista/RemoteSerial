<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'

// 用 v-if 挂载即打开；按 Esc 或提交后发出 close。标题、底部按钮由使用者给。locked 时按 Esc 不关。
defineProps<{ title: string; width?: number; locked?: boolean }>()
const emit = defineEmits<{ close: []; submit: [] }>()
const el = ref<HTMLDialogElement>()
const id = useId()
onMounted(() => el.value?.showModal())
</script>

<template>
  <dialog ref="el" :aria-labelledby="id" :style="{ '--w': (width ?? 420) + 'px' }" @close="emit('close')" @cancel="locked && $event.preventDefault()" @keydown.esc="locked && $event.preventDefault()">
    <form @submit.prevent="emit('submit')">
      <h1 :id="id">{{ title }}</h1>
      <div class="body"><slot /></div>
      <div class="acts"><slot name="actions" /></div>
    </form>
  </dialog>
</template>

<style scoped>
dialog {
  width: var(--w);
  max-width: calc(100vw - 32px);
  max-height: calc(100dvh - 32px);
  border: 0;
  border-radius: 8px;
  padding: 0;
  color: inherit;
  overflow: auto;
  overscroll-behavior: contain;
  box-shadow: 0 12px 40px rgb(0 0 0 / 0.22);
}
dialog::backdrop {
  background: rgb(0 0 0 / 0.35);
  overflow: hidden;
  overscroll-behavior: contain;
}
h1 {
  font-size: 14px;
  font-weight: 600;
  line-height: 24px;
  color: var(--ink);
  padding: 14px 20px 0;
}
.body {
  padding: 10px 20px;
  overflow-wrap: anywhere;
  --key: 88px;
}
.acts {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  padding: 6px 20px 16px;
}
</style>
