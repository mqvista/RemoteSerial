<script setup lang="ts" generic="T">
// 全站唯一的表格。列宽固定，放不下的内容省略并可悬停看全文；自己的框内滚动，不撑宽页面。
// 窄于 600 px 时每行变成名称加一行关键数据（R-005 第 8 条）。
import { RouterLink, useRouter, type RouteLocationRaw } from 'vue-router'

export interface Column<R> {
  key: string
  title: string
  width?: string
  kind?: 'num' | 'act'
  wide?: boolean | 'xl' // 只在宽于 860 px 时显示；xl 为 1120 px
  corner?: boolean // 窄窗口里放在名称那一行的右端，用于单个开关
  label?: string // 窄窗口里放在值前面，说明这个值是什么
  text?: (row: R) => string | number | undefined
}

const props = defineProps<{
  label: string
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string | number
  off?: (row: T) => boolean
  to?: (row: T) => RouteLocationRaw | undefined
  empty?: string
  minWidth?: number
}>()

const router = useRouter()

// 整行可点只是方便鼠标；键盘用名称上的链接
function open(row: T, e: MouseEvent) {
  const to = props.to?.(row)
  if (!to || (e.target as HTMLElement).closest('a,button,input,select') || window.getSelection()?.toString()) return
  void router.push(to)
}
const value = (c: Column<T>, row: T) => {
  const v = c.text?.(row)
  return v === undefined || v === null ? '' : String(v)
}
</script>

<template>
  <div class="wrap" role="region" tabindex="0" :aria-label="label">
    <table :style="minWidth ? { '--min': minWidth + 'px' } : undefined">
      <thead>
        <tr>
          <th v-for="c in columns" :key="c.key" scope="col" :class="[c.kind, { wide: c.wide, xl: c.wide === 'xl' }]" :style="c.width ? { width: c.width } : undefined">{{ c.title }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in rows" :key="rowKey(row)" :class="{ off: off?.(row), go: to?.(row) }" @click="open(row, $event)">
          <td v-for="(c, i) in columns" :key="c.key" :class="[c.kind, { wide: c.wide, xl: c.wide === 'xl', corner: c.corner, name: i === 0 }]" :title="value(c, row) || undefined" :data-l="c.label && value(c, row) ? c.label : undefined">
            <component :is="i === 0 && to?.(row) ? RouterLink : 'span'" v-if="i === 0" v-bind="to?.(row) ? { to: to(row)! } : {}" class="nm">
              <slot :name="'lead'" :row="row" />
              <span class="clip"><slot :name="c.key" :row="row">{{ value(c, row) }}</slot></span>
            </component>
            <slot v-else :name="c.key" :row="row">{{ value(c, row) }}</slot>
          </td>
        </tr>
        <tr v-if="!rows.length && empty" class="none">
          <!-- 逐列输出而不用 colspan：跨过隐藏的列时，固定布局会给它们留出宽度 -->
          <td v-for="(c, i) in columns" :key="c.key" :class="{ wide: c.wide, xl: c.wide === 'xl' }">{{ i ? '' : empty }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.wrap {
  overflow-x: auto;
  flex: none;
}
.wrap:focus-visible {
  outline-offset: -2px;
}
table {
  border-collapse: separate;
  border-spacing: 0;
  width: 100%;
  min-width: var(--min, 0);
  table-layout: fixed;
}
th,
td {
  height: var(--row);
  padding: 0 8px;
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  border-bottom: 1px solid var(--line);
  font-variant-numeric: tabular-nums;
}
th {
  height: 28px;
  font-size: 12px;
  font-weight: 400;
  color: var(--dim);
  background: var(--soft);
  border-top: 1px solid var(--line);
}
th:first-child,
td:first-child {
  padding-left: var(--pad);
}
th:last-child,
td:last-child {
  padding-right: var(--pad);
}
.wrap:first-child th {
  border-top: 0;
}
.num {
  text-align: right;
}
td.act {
  text-align: right;
}
td.act :deep(.set) {
  justify-content: flex-end;
  gap: 4px;
}
/* 下拉框的文字与同列的文字左对齐，边框伸进单元格的内边距 */
td :deep(.sel) {
  margin-left: -8px;
  padding-left: 7px;
}
.nm {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  color: var(--ink);
  text-decoration: none;
}
.nm :deep(.ic) {
  color: var(--dim);
}
.go {
  cursor: pointer;
}
tbody tr:hover td {
  background: var(--soft);
}
.off td,
.off .nm,
.off .nm :deep(.ic) {
  color: var(--off);
}
.none td {
  overflow: visible;
  color: var(--dim);
}
.none:hover td {
  background: none;
}
@container page (max-width: 1120px) {
  .xl {
    display: none;
  }
}
@container page (max-width: 860px) {
  .wide {
    display: none;
  }
}
@container page (max-width: 600px) {
  table,
  tbody {
    display: block;
    min-width: 0;
  }
  thead {
    display: none;
  }
  tbody tr {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0 14px;
    padding: 8px var(--pad);
    border-bottom: 1px solid var(--line);
    position: relative;
  }
  tbody tr:hover td {
    background: none;
  }
  td,
  td:first-child,
  td:last-child {
    display: block;
    height: auto;
    border: 0;
    padding: 0;
    line-height: 20px;
    font-size: 12px;
    color: var(--dim);
    text-align: left;
    max-width: 100%;
  }
  td.wide {
    display: block;
  }
  td.name {
    flex: 0 0 100%;
    font-size: 13px;
    line-height: 24px;
  }
  td:empty {
    display: none;
  }
  td :deep(.sel) {
    margin-left: 0;
  }
  td.act {
    flex: 0 0 100%;
    padding-top: 4px;
  }
  td.act :deep(.set) {
    justify-content: flex-start;
    flex-wrap: wrap;
  }
  td.corner {
    position: absolute;
    right: var(--pad);
    top: 7px;
  }
  td[data-l]::before {
    content: attr(data-l) ' ';
  }
}
</style>
