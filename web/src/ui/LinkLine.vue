<script setup lang="ts">
// 连线：设备、通道、使用者。实线是正在用，虚线是空闲；行数固定，状态变化只换内容。
import Icon from './Icon.vue'
import type { IconName } from './icons'

defineProps<{
  icon: IconName
  left: string
  leftSub: string
  right: string
  rightSub: string
  active: boolean
  via: string
  rates?: { label: string; value: string }[]
  problem?: string
}>()
</script>

<template>
  <div class="link" :class="{ idle: !active }">
    <div class="end">
      <Icon :name="icon" />
      <b class="clip" :title="left">{{ left }}</b>
      <span class="clip" :title="leftSub">{{ leftSub || ' ' }}</span>
    </div>
    <div class="wire">
      <span class="clip" :title="via">{{ via }}</span>
      <i />
      <span v-if="problem" class="err clip" :title="problem">{{ problem }}</span>
      <span v-else class="rt"><span v-for="r in rates" :key="r.label">{{ r.label }} <span class="hold num">{{ r.value }}</span></span></span>
    </div>
    <div class="end user">
      <Icon name="pc" />
      <b class="clip" :title="right">{{ right }}</b>
      <span class="clip">{{ rightSub || ' ' }}</span>
    </div>
  </div>
</template>

<style scoped>
.link {
  display: grid;
  grid-template-columns: minmax(0, 240px) minmax(120px, 1fr) minmax(0, 240px); /* 两端定宽，换了使用者连线也不移动 */
  align-items: center;
  gap: 16px;
  margin: 0 var(--pad) 4px;
  padding: 8px 12px;
  background: var(--soft);
  border-radius: 6px;
  flex: none;
}
.end {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 0 10px;
  min-width: 0;
}
.end .ic {
  grid-row: 1/3;
  width: 20px;
  height: 20px;
  color: var(--dim);
}
.end b {
  font-weight: 600;
  color: var(--ink);
}
.end span {
  font-size: 12px;
  line-height: 18px;
  color: var(--dim);
}
.wire {
  display: grid;
  grid-template: 18px 2px 18px / minmax(0, 1fr);
  gap: 3px;
  text-align: center;
  font-size: 12px;
  line-height: 18px;
  color: var(--ok-d);
  font-variant-numeric: tabular-nums;
}
.wire i {
  border-top: 2px solid var(--ok);
}
.wire .rt {
  color: var(--dim);
  display: flex;
  justify-content: center;
  gap: 16px;
  white-space: nowrap;
}
.num {
  --ch: 11; /* 1023.9 KB/s */
  text-align: left;
}
.idle .wire i {
  border-top: 2px dashed #c9ced6;
}
.idle .user b {
  font-weight: 400;
  color: var(--dim);
}
@container page (max-width: 860px) {
  .link {
    grid-template-columns: minmax(0, max-content) minmax(120px, 1fr) minmax(0, max-content);
  }
  .user {
    min-width: 96px;
  }
}
@container page (max-width: 600px) {
  .link {
    grid-template-columns: minmax(0, 1fr) minmax(0, max-content);
    gap: 4px 12px;
  }
  .wire {
    grid-column: 1/-1;
    grid-row: 2;
  }
}
</style>
