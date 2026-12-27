<script setup lang="ts">
import { useLabel } from './label'

// 数字用 v-model.number；width 是像素，按内容给。
withDefaults(
  defineProps<{ label?: string; type?: 'text' | 'number' | 'password'; width?: number; placeholder?: string; disabled?: boolean; why?: string; mono?: boolean; autocomplete?: string; autofocus?: boolean }>(),
  { type: 'text', autocomplete: 'off' },
)
const value = defineModel<string | number>()
const labelledby = useLabel()
</script>

<template>
  <input
    v-model="value"
    class="in"
    :class="{ mono }"
    :style="width ? { '--w': width + 'px' } : undefined"
    :type="type"
    :aria-label="label"
    :aria-labelledby="label ? undefined : labelledby"
    :placeholder="placeholder"
    :disabled="disabled"
    :title="disabled ? why : undefined"
    :autocomplete="autocomplete"
    :autofocus="autofocus"
    spellcheck="false"
  />
</template>

<style scoped>
.in {
  height: var(--ctl);
  border: 1px solid var(--edge);
  border-radius: 4px;
  background-color: #fff;
  padding: 0 8px;
  width: var(--w, 280px);
  max-width: 100%;
  min-width: 0;
  text-overflow: ellipsis;
}
.in:hover:not(:disabled) {
  border-color: var(--ok);
}
.in:disabled {
  background: var(--soft);
  color: var(--dim);
}
.in[type='number'] {
  appearance: textfield;
}
.in::-webkit-inner-spin-button {
  display: none;
}
</style>
