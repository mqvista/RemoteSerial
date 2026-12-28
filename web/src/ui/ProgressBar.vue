<script setup lang="ts">
// 不用 <progress>：改过外观后，浏览器不再播放它没有百分比时的动画，只剩一条灰条。percent 为空时来回移动。
defineProps<{ percent?: number; label: string }>()
</script>

<template>
  <div class="bar" role="progressbar" :aria-label="label" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="percent">
    <i :class="{ moving: percent === undefined }" :style="percent === undefined ? undefined : { width: percent + '%' }" />
  </div>
</template>

<style scoped>
.bar {
  height: 6px;
  border-radius: 3px;
  overflow: hidden;
  background: var(--hover);
}
i {
  display: block;
  height: 100%;
  border-radius: 3px;
  background: var(--ok);
  transition: width 0.2s;
}
.moving {
  width: 35%;
  animation: moving 1.2s ease-in-out infinite alternate;
}
@keyframes moving {
  from {
    transform: translateX(0);
  }
  to {
    transform: translateX(186%);
  }
}
</style>
