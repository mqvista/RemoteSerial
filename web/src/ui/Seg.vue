<script setup lang="ts" generic="T extends string | number | boolean">
import { useLabel } from './label'

export interface SegOption<V> {
  value: V
  label: string
  title?: string
  disabled?: boolean
}
defineProps<{ options: SegOption<T>[]; label?: string; disabled?: boolean; why?: string }>()
const value = defineModel<T>()
const labelledby = useLabel()
</script>

<template>
  <span class="seg" role="group" :aria-label="label" :aria-labelledby="label ? undefined : labelledby" :title="disabled ? why : undefined">
    <button
      v-for="o in options"
      :key="String(o.value)"
      type="button"
      :aria-pressed="o.value === value"
      :title="o.title"
      :disabled="disabled || o.disabled"
      @click="value = o.value"
    >
      {{ o.label }}
    </button>
  </span>
</template>

<style scoped>
.seg {
  display: inline-flex;
  flex-wrap: wrap;
  min-height: var(--ctl);
  background: var(--hover);
  border-radius: 4px;
  padding: 2px;
}
button {
  border: 0;
  background: none;
  border-radius: 3px;
  min-height: 24px;
  padding: 0 8px;
  cursor: pointer;
  color: var(--dim);
  white-space: nowrap;
}
button:hover:not(:disabled) {
  color: var(--ink);
}
button[aria-pressed='true'] {
  background: #fff;
  color: var(--ink);
  box-shadow: 0 0 0 1px var(--edge);
}
button:disabled {
  cursor: default;
  color: var(--off);
  transition: color 0s 0.3s; /* 见 Btn */
}
</style>
