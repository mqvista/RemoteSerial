<script setup lang="ts">
defineProps<{ kind?: 'ok' | 'warn' | 'err' | '' }>()
</script>

<template>
  <span class="tag" :class="kind"><slot /></span>
</template>

<style scoped>
.tag {
  font-size: 12px;
  line-height: 18px;
  border-radius: 3px;
  padding: 0 6px;
  background: var(--hover);
  white-space: nowrap;
  flex: none;
}
.ok {
  background: var(--ok-bg);
  color: var(--ok-d);
}
.warn {
  background: var(--warn-bg);
  color: var(--warn);
}
.err {
  background: var(--err-bg);
  color: #b02440;
}
</style>
