<script setup lang="ts">
import { useLabel } from './label'

defineProps<{ label?: string; disabled?: boolean; why?: string }>()
const on = defineModel<boolean>()
const labelledby = useLabel()
</script>

<template>
  <input
    v-model="on"
    type="checkbox"
    role="switch"
    class="sw"
    :aria-label="label"
    :aria-labelledby="label ? undefined : labelledby"
    :disabled="disabled"
    :title="disabled ? why : undefined"
  />
</template>

<style scoped>
.sw {
  appearance: none;
  width: 32px;
  height: 18px;
  border-radius: 9px;
  background: var(--off-fill);
  position: relative;
  cursor: pointer;
  flex: none;
  display: block;
}
.sw::after {
  content: '';
  position: absolute;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  background: #fff;
  top: 2px;
  left: 2px;
  transition: left 0.15s;
}
.sw:checked {
  background: var(--ok);
}
.sw:checked::after {
  left: 16px;
}
.sw:disabled {
  opacity: 0.5;
  cursor: default;
  transition: opacity 0s 0.3s; /* 见 Btn */
}
</style>
