<script setup lang="ts">
import { provideLabel } from './label'

defineProps<{ label: string }>()
const id = provideLabel()
</script>

<template>
  <div class="f">
    <span :id="id" class="l">{{ label }}</span>
    <div class="set wrap"><slot /></div>
  </div>
</template>

<style scoped>
.f {
  display: grid;
  grid-template-columns: var(--key) minmax(0, 1fr);
  align-items: center;
  min-height: 36px;
  gap: 0 12px;
}
.l {
  color: var(--dim);
}
.set {
  padding-block: 4px;
  overflow-wrap: anywhere;
}
</style>
