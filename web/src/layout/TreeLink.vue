<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, useRoute, useRouter, type RouteLocationRaw } from 'vue-router'
import Icon from '@/ui/Icon.vue'
import type { IconName } from '@/ui/icons'

const props = defineProps<{ to: RouteLocationRaw; label: string; icon?: IconName; light?: string; meta?: string; off?: boolean; kid?: boolean; badge?: number }>()
const route = useRoute()
const router = useRouter()
// 同一个对象的各标签都算当前位置；远端下面的设备只是快捷入口，不标
const current = computed(() => {
  if (props.kid) return false
  const target = router.resolve(props.to)
  return target.name === route.name && (target.params.id ?? target.params.slug) === (route.params.id ?? route.params.slug)
})
</script>

<template>
  <RouterLink :to="to" class="node" :class="{ kid, off }" :aria-current="current ? 'page' : undefined">
    <i v-if="light" class="dot" :class="{ ok: light === 'on', bad: light === 'bad' }" />
    <Icon v-else-if="icon" :name="icon" />
    <span class="t" :title="label">{{ label }}</span>
    <span v-if="badge" class="badge">{{ badge }}</span>
    <span v-else class="m" :title="meta">{{ meta }}</span>
  </RouterLink>
</template>

<style scoped>
.node {
  display: grid;
  grid-template-columns: 16px minmax(48px, 1fr) fit-content(50%);
  align-items: center;
  gap: 8px;
  height: 30px;
  padding: 0 8px;
  border-radius: 4px;
  color: var(--text);
  text-decoration: none;
  outline-offset: -2px;
}
.node .ic,
.m {
  color: var(--dim);
}
.node:hover {
  background: var(--hover);
}
.node[aria-current='page'] {
  background: var(--ok-bg);
  color: var(--ok-d);
}
.node[aria-current='page'] .ic,
.node[aria-current='page'] .m {
  color: inherit;
}
.t,
.m {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.m {
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.dot {
  justify-self: center;
}
.kid {
  padding-left: 32px;
}
.off:not([aria-current='page']) .t,
.off:not([aria-current='page']) .ic {
  color: var(--off);
}
.badge {
  background: var(--err);
  color: #fff;
  border-radius: 8px;
  font-size: 11px;
  line-height: 16px;
  min-width: 16px;
  padding: 0 5px;
  text-align: center;
}
</style>
