<script setup lang="ts">
// 设置页的一组：左列组名，右列字段。
defineProps<{ title: string }>()
</script>

<template>
  <section class="group">
    <h2>{{ title }}</h2>
    <div><slot /></div>
  </section>
</template>

<style scoped>
.group {
  display: grid;
  grid-template-columns: 128px minmax(0, 1fr);
  padding: 14px var(--pad);
  border-bottom: 1px solid var(--line);
}
.group:last-of-type {
  border-bottom: 0;
}
h2 {
  font-size: 13px;
  font-weight: 600;
  line-height: 20px;
  padding: 8px 12px 0 0;
  color: var(--ink);
  overflow-wrap: anywhere;
}
@container page (max-width: 600px) {
  .group {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
