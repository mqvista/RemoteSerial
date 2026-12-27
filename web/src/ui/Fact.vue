<script setup lang="ts">
// 一行事实。值未知时留空位，不改变行数；长值换行。
import { provideLabel } from './label'

defineProps<{ label: string; value?: string | number | null }>()
const id = provideLabel()
</script>

<template>
  <div class="kv">
    <dt :id="id">{{ label }}</dt>
    <dd><slot>{{ value === '' || value == null ? '–' : value }}</slot></dd>
    <dd v-if="$slots.action" class="a"><slot name="action" /></dd>
  </div>
</template>

<style scoped>
.kv {
  display: grid;
  grid-template-columns: minmax(84px, max-content) minmax(0, 1fr) auto;
  align-items: center;
  column-gap: 8px;
  min-height: 28px;
}
dt {
  color: var(--dim);
}
dd {
  min-width: 0;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}
.a {
  display: flex;
  gap: 4px;
  align-items: center;
}
</style>
