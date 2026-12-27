<script setup lang="ts">
defineProps<{ kind?: 'warn' | 'err' | 'info' }>()
</script>

<template>
  <div class="alert" :class="kind ?? 'warn'" role="status">
    <span class="text"><slot /></span>
    <slot name="action" />
  </div>
</template>

<style scoped>
.alert {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 12px;
  padding: 6px var(--pad);
  min-height: 40px;
  flex: none;
}
.text {
  overflow-wrap: anywhere;
  min-width: 0;
}
.warn {
  background: var(--warn-bg);
  color: var(--warn);
}
.err {
  background: var(--err-bg);
  color: #b02440;
}
.info {
  background: var(--soft);
  color: var(--text);
}
</style>
