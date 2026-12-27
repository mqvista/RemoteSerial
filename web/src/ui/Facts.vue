<script setup lang="ts">
defineProps<{ title?: string }>()
</script>

<template>
  <section class="facts">
    <h2 v-if="title">{{ title }}</h2>
    <dl><slot /></dl>
  </section>
</template>

<style scoped>
h2 {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  height: 36px;
  display: flex;
  align-items: center;
  margin-top: 4px;
}
</style>
