<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Page from '@/ui/Page.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import IconButton from '@/ui/IconButton.vue'
import SelectBox from '@/ui/SelectBox.vue'
import Tag from '@/ui/Tag.vue'
import { errorText } from '@/ui/feedback'
import { api } from '@/api'
import type { LogEntry } from '@/api'
import { m } from '@/i18n/msg'

const entries = ref<(LogEntry & { id: number })[] | null>(null)
const failed = ref('')
const level = ref('debug')
const paused = ref(false)
const wrapped = ref<number | null>(null)
let timer: number | undefined

async function load() {
  try {
    const list = (await api.logs(500, level.value)).entries
    entries.value = list.map((e, id) => ({ ...e, id })).reverse()
    failed.value = ''
  } catch (e) {
    failed.value = errorText(e)
  }
}
onMounted(() => {
  void load()
  timer = window.setInterval(() => paused.value || load(), 3000)
})
onBeforeUnmount(() => window.clearInterval(timer))
watch(level, load)

const names: Record<string, () => string> = { DEBUG: () => m('log.debug'), INFO: () => m('log.info'), WARN: () => m('log.warn'), ERROR: () => m('log.error') }
const clock = (t: string) => {
  const d = new Date(t)
  const pad = (n: number) => String(n).padStart(2, '0')
  const time = [d.getHours(), d.getMinutes(), d.getSeconds()].map(pad).join(':')
  return d.toDateString() === new Date().toDateString() ? time : `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${time}`
}
const columns = computed<Column<LogEntry & { id: number }>[]>(() => [
  { key: 'time', title: m('ui.time'), width: '128px', text: (e) => clock(e.time) },
  { key: 'level', title: m('log.level'), width: '80px', text: (e) => names[e.level]?.() ?? e.level },
  { key: 'msg', title: m('log.message'), width: '40%', text: (e) => e.msg },
  { key: 'attrs', title: m('log.fields'), text: (e) => e.attrs },
])
function download() {
  const text = (entries.value ?? [])
    .slice()
    .reverse()
    .map((e) => [e.time, e.level, e.msg, e.attrs].filter(Boolean).join(' '))
    .join('\n')
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([text + '\n'], { type: 'text/plain;charset=utf-8' }))
  a.download = `rsagent-${new Date().toISOString().replace(/[:.]/g, '-')}.log`
  a.click()
  URL.revokeObjectURL(a.href)
}
</script>

<template>
  <Page :title="m('nav.logs')">
    <template #actions>
      <SelectBox
        v-model="level"
        :label="m('log.level')"
        :width="136"
        :options="[
          { value: 'debug', label: m('ui.all') },
          { value: 'info', label: m('log.andAbove', { level: m('log.info') }) },
          { value: 'warn', label: m('log.andAbove', { level: m('log.warn') }) },
          { value: 'error', label: m('log.error') },
        ]"
      />
      <IconButton icon="pause" :label="m('log.pause')" :pressed="paused" @click="paused = !paused" />
      <IconButton icon="dl" :label="m('ui.download')" @click="download" />
    </template>
    <p v-if="failed" class="err fail">{{ failed }}</p>
    <DataGrid :label="m('nav.logs')" :columns="columns" :rows="entries ?? []" :row-key="(e) => e.id" :empty="entries ? m('ui.none') : ''">
      <template #level="{ row }"><Tag v-if="row.level === 'WARN' || row.level === 'ERROR'" :kind="row.level === 'WARN' ? 'warn' : 'err'">{{ names[row.level]() }}</Tag><template v-else>{{ names[row.level]?.() ?? row.level }}</template></template>
      <template #attrs="{ row }"><button type="button" class="more mono" :class="{ wrapped: wrapped === row.id }" :aria-expanded="wrapped === row.id" @click="wrapped = wrapped === row.id ? null : row.id">{{ row.attrs }}</button></template>
    </DataGrid>
  </Page>
</template>

<style scoped>
.fail {
  padding: 8px var(--pad);
}
/* 点一下展开全文：触屏没有悬停 */
.more {
  display: block;
  width: 100%;
  border: 0;
  background: none;
  padding: 0;
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
  outline-offset: -2px;
}
.wrapped {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  padding-block: 8px;
}
</style>
