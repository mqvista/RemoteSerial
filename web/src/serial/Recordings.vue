<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import Btn from '@/ui/Btn.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import IconButton from '@/ui/IconButton.vue'
import Seg from '@/ui/Seg.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { BridgeStatus, CaptureFile } from '@/api'
import { refresh } from '@/stores/status'
import { formatBytes, formatWhen, sinceText } from '@/utils/format'
import { m } from '@/i18n/msg'

const props = defineProps<{ bridge: BridgeStatus }>()
const files = ref<CaptureFile[] | null>(null)
const all = ref(false) // 已删除的串口留下的录制只在「全部」里
const busy = ref(false)
const recording = computed(() => props.bridge.capture.active)
const shown = computed(() => (files.value ?? []).filter((f) => all.value || f.name.startsWith(`capture-${props.bridge.id}-`)))

async function load() {
  try {
    files.value = (await api.captures()).files
  } catch (e) {
    toast.fail(e)
  }
}
onMounted(load)
watch(recording, load)

async function toggle() {
  busy.value = true
  try {
    await (recording.value ? api.captureStop(props.bridge.id) : api.captureStart(props.bridge.id))
    await refresh()
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
function download(f: CaptureFile) {
  const a = document.createElement('a')
  a.href = `/api/captures/${encodeURIComponent(f.name)}`
  a.download = f.name
  a.click()
}
async function remove(f: CaptureFile) {
  if (!(await confirm(m('capture.deleteTitle'), f.name, m('ui.delete')))) return
  try {
    await api.deleteCapture(f.name)
  } catch (e) {
    toast.fail(e)
  }
  await load()
}
const columns = computed<Column<CaptureFile>[]>(() => [
  { key: 'name', title: m('capture.file'), text: (f) => f.name },
  { key: 'dir', title: m('traffic.direction'), width: '88px', wide: true, text: (f) => (f.name.includes('.rx.') ? m('serial.rx') : f.name.includes('.tx.') ? m('serial.tx') : '') },
  { key: 'size', title: m('ui.size'), width: '96px', kind: 'num', text: (f) => formatBytes(f.size) },
  { key: 'time', title: m('ui.time'), width: '168px', wide: true, text: (f) => formatWhen(f.modTime) },
  { key: 'act', title: '', width: '96px', kind: 'act' },
])
</script>

<template>
  <div class="tools">
    <Btn :kind="recording ? undefined : 'primary'" :alt="recording ? m('capture.start') : m('capture.stop')" :busy="busy" :disabled="!bridge.enabled" :why="m('serial.stopped')" @click="toggle">{{ recording ? m('capture.stop') : m('capture.start') }}</Btn>
    <template v-if="recording">
      <span class="hold" :style="{ '--ch': 12 }">{{ sinceText(bridge.capture.started) }}</span>
      <span class="hold" :style="{ '--ch': 9 }">{{ formatBytes(bridge.capture.rxBytes + bridge.capture.txBytes) }}</span>
    </template>
    <span class="grow" />
    <Seg v-model="all" :label="m('capture.scope')" :options="[{ value: false, label: m('capture.thisPort') }, { value: true, label: m('ui.all') }]" />
  </div>
  <DataGrid :label="m('serial.recordings')" :columns="columns" :rows="shown" :row-key="(f) => f.name" :empty="files ? m('ui.none') : ''">
    <template #act="{ row }">
      <span class="set">
        <IconButton icon="dl" :label="m('ui.download')" @click="download(row)" />
        <IconButton icon="del" :label="m('ui.delete')" danger @click="remove(row)" />
      </span>
    </template>
  </DataGrid>
</template>
