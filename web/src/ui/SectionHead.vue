<script setup lang="ts">
defineProps<{ title: string; count?: number }>()
</script>

<template>
  <div class="gh">
    <h2>{{ title }}</h2>
    <span v-if="count" class="n">{{ count }}</span>
    <span class="grow" />
    <slot />
  </div>
</template>

<style scoped>
.gh {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  padding: 4px var(--pad) 0;
}
h2 {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.n {
  color: var(--dim);
  font-size: 12px;
}
</style>
