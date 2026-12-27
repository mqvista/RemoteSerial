<script setup lang="ts">
import { icons, type IconName } from './icons'

defineProps<{ name: IconName }>()
</script>

<template>
  <!-- eslint-disable-next-line vue/no-v-html -- 内容只来自 icons.ts -->
  <svg class="ic" viewBox="0 0 16 16" aria-hidden="true" v-html="icons[name]" />
</template>

<style>
.ic {
  width: 16px;
  height: 16px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.4;
  stroke-linecap: round;
  stroke-linejoin: round;
  flex: none;
  display: block;
}
</style>
