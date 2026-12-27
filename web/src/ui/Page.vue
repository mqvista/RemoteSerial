<script setup lang="ts">
// 一个工作区：标题行、连线、标签固定在上方，内容自己滚动。
import { inject, watchEffect } from 'vue'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import IconButton from './IconButton.vue'
import { menuKey } from './menu'
import { m } from '@/i18n/msg'

const props = defineProps<{ title: string; tabs?: { label: string; to: RouteLocationRaw; active: boolean }[] }>()
const menu = inject(menuKey, undefined)
watchEffect(() => {
  document.title = props.title ? props.title + ' - rsagent' : 'rsagent'
})
</script>

<template>
  <div class="bar1">
    <IconButton v-if="menu?.narrow.value" class="menu" icon="menu" :label="m('ui.menu')" aria-controls="side" :aria-expanded="menu.open.value" @click="menu.show()" />
    <h1 :title="title">{{ title }}</h1>
    <slot name="tag" />
    <span class="grow" />
    <span v-if="$slots.actions" class="acts"><slot name="actions" /></span>
  </div>
  <slot name="link" />
  <nav v-if="tabs" class="tabs" :aria-label="title">
    <RouterLink v-for="t in tabs" :key="t.label" :to="t.to" replace :aria-current="t.active ? 'page' : undefined">{{ t.label }}</RouterLink>
  </nav>
  <div class="view"><slot /></div>
</template>

<style scoped>
.bar1 {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 48px;
  padding: 8px var(--pad);
  flex: none;
}
h1 {
  font-size: 16px;
  line-height: 24px;
  font-weight: 600;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}
.menu {
  margin-left: -6px;
}
.acts {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: none;
}
.tabs {
  display: flex;
  gap: 20px;
  padding: 0 var(--pad);
  flex: none;
  overflow-x: auto;
  scrollbar-width: none;
}
.tabs a {
  position: relative;
  line-height: 34px;
  white-space: nowrap;
  flex: none;
  color: var(--dim);
  text-decoration: none;
  outline-offset: -2px;
}
.tabs a:hover {
  color: var(--ink);
}
.tabs a[aria-current] {
  color: var(--ok-d);
}
.tabs a[aria-current]::after {
  content: '';
  position: absolute;
  inset: auto 0 0;
  border-bottom: 2px solid var(--ok);
}
.view {
  flex: 1;
  min-height: 0;
  overflow: auto;
  border-top: 1px solid var(--line);
}
@container page (max-width: 600px) {
  .bar1 {
    flex-wrap: wrap;
  }
  .grow {
    flex: 1 1 0;
  }
  .acts {
    flex: 0 0 100%;
    flex-wrap: wrap;
  }
}
</style>
