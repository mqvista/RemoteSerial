<script setup lang="ts" generic="T extends string | number">
import { useLabel } from './label'

defineProps<{ options: { value: T; label: string }[]; label?: string; width?: number; disabled?: boolean; why?: string }>()
const value = defineModel<T>()
const labelledby = useLabel()
</script>

<template>
  <select
    v-model="value"
    class="sel"
    :style="width ? { '--w': width + 'px' } : undefined"
    :aria-label="label"
    :aria-labelledby="label ? undefined : labelledby"
    :disabled="disabled"
    :title="disabled ? why : undefined"
  >
    <option v-for="o in options" :key="o.value" :value="o.value">{{ o.label }}</option>
  </select>
</template>

<style scoped>
.sel {
  height: var(--ctl);
  border: 1px solid var(--edge);
  border-radius: 4px;
  background-color: #fff;
  padding: 0 8px;
  width: var(--w, 280px);
  max-width: 100%;
  min-width: 0;
  appearance: none;
  padding-right: 24px;
  text-overflow: ellipsis;
  background: #fff
    url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='16' height='16' fill='none' stroke='%236b7178' stroke-width='1.4' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m5 6.5 3 3 3-3'/%3E%3C/svg%3E")
    no-repeat right 4px center;
}
.sel:hover:not(:disabled) {
  border-color: var(--ok);
}
.sel:disabled {
  background-color: var(--soft);
  color: var(--dim);
}
</style>
