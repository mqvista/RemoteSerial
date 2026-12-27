<script setup lang="ts">
import Icon from './Icon.vue'
import type { IconName } from './icons'

// pressed 只用于可切换的按钮；不给时不输出 aria-pressed（Vue 会把缺省的布尔属性变成 false）
withDefaults(defineProps<{ icon: IconName; label: string; danger?: boolean; pressed?: boolean; disabled?: boolean; why?: string }>(), { pressed: undefined })
</script>

<template>
  <button
    type="button"
    class="ib"
    :class="{ danger }"
    :title="disabled && why ? why : label"
    :aria-label="label"
    :aria-pressed="pressed"
    :disabled="disabled"
  >
    <Icon :name="icon" />
  </button>
</template>

<style scoped>
.ib {
  width: var(--ctl);
  height: var(--ctl);
  border: 0;
  background: none;
  border-radius: 4px;
  display: inline-grid;
  place-items: center;
  cursor: pointer;
  color: var(--dim);
  flex: none;
  padding: 0;
}
.ib:hover {
  background: var(--hover);
  color: var(--ink);
}
.ib.danger:hover {
  background: var(--err-bg);
  color: var(--err);
}
.ib[aria-pressed='true'] {
  background: var(--ok-bg);
  color: var(--ok-d);
}
.ib:disabled {
  color: var(--off-fill);
  background: none;
  cursor: default;
  transition: color 0s 0.3s; /* 见 Btn */
}
</style>
