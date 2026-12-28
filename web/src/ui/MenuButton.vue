<script setup lang="ts">
// 图标按钮加一个小菜单，用原生 popover 关闭与置顶。
import { ref } from 'vue'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import Icon from './Icon.vue'
import IconButton from './IconButton.vue'
import type { IconName } from './icons'

defineProps<{ icon: IconName; label: string; items: { icon: IconName; label: string; to: RouteLocationRaw; disabled?: boolean; why?: string }[] }>()
const box = ref<HTMLElement>()
const at = ref({ left: '0', top: '0' })

function open(e: MouseEvent) {
  const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
  at.value = { left: `${Math.max(8, r.right - 160)}px`, top: `${r.bottom + 4}px` }
  box.value?.togglePopover()
}
</script>

<template>
  <IconButton :icon="icon" :label="label" aria-haspopup="menu" @click="open" />
  <div ref="box" popover="auto" role="menu" class="pop" :style="at">
    <template v-for="i in items" :key="i.label">
      <span v-if="i.disabled" role="menuitem" aria-disabled="true" :title="i.why"><Icon :name="i.icon" />{{ i.label }}</span>
      <RouterLink v-else role="menuitem" :to="i.to" @click="box?.hidePopover()"><Icon :name="i.icon" />{{ i.label }}</RouterLink>
    </template>
  </div>
</template>

<style scoped>
.pop {
  position: fixed;
  inset: auto;
  margin: 0;
  width: 160px;
  padding: 4px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: #fff;
  box-shadow: 0 6px 20px rgb(0 0 0 / 0.14);
}
a,
span {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 30px;
  padding: 0 8px;
  border-radius: 4px;
  color: inherit;
  text-decoration: none;
}
span {
  color: var(--off);
}
a:hover {
  background: var(--hover);
}
a .ic {
  color: var(--dim);
}
</style>
