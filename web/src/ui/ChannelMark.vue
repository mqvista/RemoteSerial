<script setup lang="ts">
// 状态灯只用于通道。
defineProps<{ name: string; state?: 'on' | 'off' | 'bad' }>()
</script>

<template>
  <span class="ch"><i class="dot" :class="{ ok: state === 'on', bad: state === 'bad' }" /><span class="clip">{{ name }}</span></span>
</template>

<style scoped>
.ch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  vertical-align: middle;
}
</style>
