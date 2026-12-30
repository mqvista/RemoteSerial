<script setup lang="ts">
// 收发：监看双向流量，或当作终端直接输入。打开即开始监看，不占用串口。
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import IconButton from '@/ui/IconButton.vue'
import Seg from '@/ui/Seg.vue'
import SelectBox from '@/ui/SelectBox.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import TextBox from '@/ui/TextBox.vue'
import { copyText } from '@/ui/copy'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { BridgeStatus, SerialPort } from '@/api'
import { status } from '@/stores/status'
import { isRaw, serialSource, virtualName } from '@/stores/devices'
import { formatBytes, listText } from '@/utils/format'
import { DIR_GAP, DIR_RX, MonitorRenderer, parseFrame, parseHex, prefixWidth, readRows, type TrafficRecord } from '@/utils/monitor'
import { locale } from '@/i18n'
import { m } from '@/i18n/msg'

// remote 为串口所在的远端，不给时是本机的串口；access 插槽换掉「存取」一组
const props = defineProps<{ bridge: BridgeStatus; remote?: string }>()
defineSlots<{ access?(): unknown }>()

// ---- 偏好（每个浏览器各自记住） ----
const PREF_KEY = 'rsagent.term'
interface Prefs {
  view: 'monitor' | 'terminal'
  showRx: boolean
  showTx: boolean
  timestamp: boolean
  copyPrefix: boolean // 复制时带上行首的时间与方向
  hex: boolean
  gapMs: number
  lineEnding: '' | '\r' | '\n' | '\r\n'
  sendHex: boolean
  sendTo: 'serial' | 'client' // 发往串口，或发给正在使用的一端
}
const prefs = reactive<Prefs>({ view: 'monitor', showRx: true, showTx: true, timestamp: true, copyPrefix: true, hex: false, gapMs: 100, lineEnding: '\r\n', sendHex: false, sendTo: 'serial' })
try {
  Object.assign(prefs, JSON.parse(localStorage.getItem(PREF_KEY) || '{}'))
} catch {
  // 忽略
}
watch(prefs, () => {
  try {
    localStorage.setItem(PREF_KEY, JSON.stringify(prefs))
  } catch {
    // 忽略
  }
})
const directions = computed({
  get: () => (prefs.showRx && prefs.showTx ? 'both' : prefs.showRx ? 'rx' : 'tx'),
  set: (v: string) => {
    prefs.showRx = v !== 'tx'
    prefs.showTx = v !== 'rx'
  },
})

const writable = ref(false)
const online = ref(false)
const paused = ref(false)
const live = ref<{ deviceOpen: boolean; dtr: boolean; rts: boolean; client?: string } | null>(null)
const canWrite = computed(() => online.value && writable.value)
const whyNot = computed(() => (online.value ? m('traffic.readOnly') : m('traffic.disconnected')))

const termEl = ref<HTMLDivElement>()
let term: Terminal | null = null
let fit: FitAddon | null = null
let ws: WebSocket | null = null
let resizeObs: ResizeObserver | null = null
let retry: number | undefined

// ---- 流量记录：切换显示选项时据此重绘 ----
const RECORD_LIMIT = 4 << 20
let records: TrafficRecord[] = []
let recordBytes = 0
const gapText = (missed?: number) => (missed === undefined ? m('traffic.interrupted') : m('traffic.missedBytes', { count: missed.toLocaleString(locale.value) }))
const newRenderer = () => new MonitorRenderer({ ...prefs, gapText, cols: term?.cols ?? 0 })
let renderer = newRenderer()

function renderRecord(r: TrafficRecord): string | Uint8Array {
  if (prefs.view === 'terminal') return r.dir === DIR_RX ? r.data : ''
  return renderer.render(r)
}

// ---- 缺失：跟不上，或断线太久（R-016） ----
let at: { log: string; pos: number } | null = null // 读到哪里，重连时从这里接着读
const missed = ref(0)
const breaks = ref(0) // 对方重新启动过，缺多少数不出来
const uncounted = ref(false) // 对方版本较旧，缺了也不说
const missedText = computed(() => (uncounted.value ? m('traffic.missedUnknown') : listText((missed.value > 0 || !breaks.value) && formatBytes(missed.value), breaks.value > 0 && m('traffic.breaks', { count: breaks.value }))))

function addRecords(list: TrafficRecord[]) {
  for (const r of list) {
    if (at) at.pos += r.missed ?? r.data.length
    missed.value += r.missed ?? 0
    // 帧里的数据是整块缓冲区的视图，复制出来以便单独保留
    const rec = { ...r, data: r.data.slice() }
    records.push(rec)
    recordBytes += rec.data.length
    if (!paused.value && term) {
      const out = renderRecord(rec)
      if (out.length) term.write(out)
    }
  }
  if (recordBytes > RECORD_LIMIT) {
    let drop = 0
    while (recordBytes > RECORD_LIMIT * 0.75 && drop < records.length - 1) recordBytes -= records[drop++].data.length
    records = records.slice(drop)
  }
}

/** 按当前选项从记录重画整个画面，up 为画完后停在离底部多少行。 */
function rerender(up = 0) {
  if (!term) return
  renderer = newRenderer()
  term.reset()
  // 拼成大块写入，比逐条写快得多
  let text = ''
  for (const r of records) {
    const out = renderRecord(r)
    if (typeof out === 'string') text += out
    else {
      if (text) term.write(text)
      text = ''
      term.write(out)
    }
    if (text.length > 256 << 10) {
      term.write(text)
      text = ''
    }
  }
  term.write(text, () => up && term?.scrollLines(-up))
}
// 换了宽度要重新折行；暂停时不动画面，继续时会重画
let resized: number | undefined
function onResize() {
  window.clearTimeout(resized)
  resized = window.setTimeout(() => {
    if (!term || paused.value || prefs.view !== 'monitor') return
    const { baseY, viewportY } = term.buffer.active
    rerender(baseY - viewportY)
  }, 150)
}
watch(() => [prefs.view, prefs.showRx, prefs.showTx, prefs.timestamp, prefs.hex, prefs.gapMs], () => rerender())
watch(paused, (p) => p || rerender())
watch(() => prefs.view, (v) => v === 'terminal' && term?.focus())

function connect() {
  close()
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const sock = new WebSocket(`${proto}://${location.host}/ws${props.remote ? `/remotes/${encodeURIComponent(props.remote)}` : ''}/term/${encodeURIComponent(props.bridge.id)}?mode=${writable.value ? 'rw' : 'ro'}&from=${at ? `${at.log}:${at.pos}` : ''}`)
  let started = false
  sock.binaryType = 'arraybuffer'
  sock.onopen = () => {
    if (ws !== sock) return
    online.value = true
    if (prefs.view === 'terminal') term?.focus()
  }
  sock.onmessage = (ev) => {
    if (ws !== sock) return
    if (ev.data instanceof ArrayBuffer) return addRecords(parseFrame(ev.data))
    try {
      const msg = JSON.parse(ev.data)
      if (msg.type === 'start') {
        started = true
        uncounted.value = false
        if (at && !msg.resumed) {
          breaks.value++
          addRecords([{ dir: DIR_GAP, time: msg.time, data: new Uint8Array() }])
        }
        at = { log: msg.log, pos: msg.pos }
      } else if (msg.type === 'status') {
        if (!started) {
          // 旧版本总是从最近的历史重新发起
          started = true
          uncounted.value = true
          at = null
          clear()
        }
        live.value = msg
      }
    } catch {
      // 忽略坏消息
    }
  }
  sock.onclose = () => {
    if (ws !== sock) return
    ws = null
    online.value = false
    retry = window.setTimeout(connect, 2000)
  }
  sock.onerror = () => sock.close()
  ws = sock
}
function close() {
  window.clearTimeout(retry)
  const old = ws
  ws = null
  old?.close()
  online.value = false
}
watch(writable, connect)

function command(cmd: Record<string, unknown>) {
  if (canWrite.value) ws?.send(JSON.stringify(cmd))
}
const line = (name: 'dtr' | 'rts') => computed({ get: () => live.value?.[name] ?? props.bridge[name], set: (on: boolean) => command({ type: name, on }) })
const dtr = line('dtr')
const rts = line('rts')

// ---- 发送 ----
const HISTORY_KEY = 'rsagent.term.history'
const input = ref('')
let history: string[] = []
try {
  history = JSON.parse(localStorage.getItem(HISTORY_KEY) || '[]')
} catch {
  history = []
}
let historyPos = -1

function toBase64(b: Uint8Array): string {
  let s = ''
  for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000))
  return btoa(s)
}

function send() {
  if (!canWrite.value) return
  const v = input.value
  const bytes = prefs.sendHex ? parseHex(v) : new TextEncoder().encode(v + prefs.lineEnding)
  if (!bytes) return toast.warn(m('traffic.badHex'))
  if (!bytes.length) return
  if (prefs.sendTo === 'client') {
    if (!live.value?.client) return toast.warn(m('traffic.noUser'))
    command({ type: 'client', data: toBase64(bytes) }) // 像是设备输出的一样
  } else ws?.send(bytes)
  if (v) {
    history = [v, ...history.filter((h) => h !== v)].slice(0, 50)
    try {
      localStorage.setItem(HISTORY_KEY, JSON.stringify(history))
    } catch {
      // 忽略
    }
  }
  historyPos = -1
  input.value = ''
}

function onKey(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.isComposing) {
    e.preventDefault()
    send()
  } else if (e.key === 'ArrowUp' && history.length) {
    e.preventDefault()
    historyPos = Math.min(historyPos + 1, history.length - 1)
    input.value = history[historyPos]
  } else if (e.key === 'ArrowDown' && historyPos >= 0) {
    e.preventDefault()
    historyPos--
    input.value = historyPos >= 0 ? history[historyPos] : ''
  }
}

function clear() {
  records = []
  recordBytes = 0
  renderer = newRenderer()
  term?.reset()
}

const readOptions = (withPrefix: boolean) => ({ left: monitor.value ? prefixWidth(prefs) : 0, withPrefix, hex: prefs.hex })

/** 选中的文字；按住 Alt 选的矩形区域照原样取。 */
function selected(): string {
  const range = term?.getSelectionPosition()
  if (!term || !range) return ''
  const raw = term.getSelection()
  const plain = readRows(term.buffer.active, range, { left: 0, withPrefix: true, hex: false }).join('\n')
  const same = (s: string) => s.replace(/\r/g, '').replace(/\xa0/g, ' ')
  return same(raw) === same(plain) ? readRows(term.buffer.active, range, readOptions(prefs.copyPrefix)).join('\n') : raw
}
async function copySelected() {
  try {
    await copyText(selected())
    // 终端视图里再按一次 Ctrl+C 就是发给设备的
    if (!monitor.value) term?.clearSelection()
    term?.focus()
  } catch (e) {
    toast.fail(e)
  }
}
function onCopy(e: ClipboardEvent) {
  if (!term?.hasSelection()) return
  e.clipboardData?.setData('text/plain', selected())
  e.preventDefault()
  e.stopPropagation()
}

function download() {
  if (!term) return
  const buf = term.buffer.active
  const lines = readRows(buf, { start: { x: 0, y: 0 }, end: { x: term.cols, y: buf.length - 1 } }, readOptions(true))
  while (lines.length && !lines[lines.length - 1]) lines.pop()
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([lines.join('\n') + '\n'], { type: 'text/plain;charset=utf-8' }))
  a.download = `${props.bridge.id}-${new Date().toISOString().replace(/[:.]/g, '-')}.txt`
  a.click()
  URL.revokeObjectURL(a.href)
}

onMounted(() => {
  term = new Terminal({
    cursorBlink: true,
    fontSize: 13,
    fontFamily: '"Cascadia Mono", Consolas, Menlo, monospace',
    scrollback: 20000,
    theme: { background: '#101418', foreground: '#d7dde4', green: '#4fd28f', yellow: '#e8b339', red: '#f47a80', scrollbarSliderBackground: '#4a525c', scrollbarSliderHoverBackground: '#6b7480', scrollbarSliderActiveBackground: '#8a939f' },
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.open(termEl.value!)
  // 只有终端视图把按键直接送往设备；监看视图从下方输入框发送
  term.onData((d) => {
    if (prefs.view === 'terminal' && canWrite.value) ws?.send(new TextEncoder().encode(d === '\r' ? prefs.lineEnding || '\r' : d))
  })
  term.attachCustomKeyEventHandler((e) => {
    if (e.type !== 'keydown' || !(e.ctrlKey || e.metaKey) || e.altKey || e.key.toLowerCase() !== 'c' || !term?.hasSelection()) return true
    e.preventDefault()
    void copySelected()
    return false
  })
  term.onResize(onResize)
  resizeObs = new ResizeObserver(() => fit?.fit())
  resizeObs.observe(termEl.value!)
  connect()
  void loadAdapter()
})
onBeforeUnmount(() => {
  close()
  window.clearTimeout(resized)
  resizeObs?.disconnect()
  term?.dispose()
  term = null
})

// ---- 信息栏 ----
const adapter = ref<SerialPort>()
async function loadAdapter() {
  try {
    const name = props.bridge.resolvedPort || props.bridge.port
    adapter.value = (await api.serialPorts(props.remote)).ports.find((p) => p.name === name)
  } catch {
    // 只是补充信息，读不到就留空
  }
}
watch(() => props.bridge.deviceOpen, loadAdapter)

const networkHost = computed(() => {
  const ts = status.value?.tailscale
  return ts?.state === 'Running' ? ts.dnsName?.split('.')[0] || ts.ip || '' : ''
})
const gaps = computed(() => [{ value: 0, label: m('traffic.noWrap') }, ...[10, 20, 50, 100, 200, 500, 1000].map((n) => ({ value: n, label: m('traffic.wrapAfter', { ms: n }) }))])
const endings = computed(() => [
  { value: '\r\n' as const, label: 'CRLF' },
  { value: '\n' as const, label: 'LF' },
  { value: '\r' as const, label: 'CR' },
  { value: '' as const, label: m('traffic.noEnding') },
])
const monitor = computed(() => prefs.view === 'monitor')
const noLines = computed(() => isRaw(props.bridge.port))
</script>

<template>
  <div class="split">
    <div class="mainc">
      <div class="tools">
        <Seg v-model="prefs.view" :label="m('traffic.view')" :options="[{ value: 'monitor', label: m('traffic.monitor') }, { value: 'terminal', label: m('traffic.terminal') }]" />
        <Seg v-model="writable" :label="m('traffic.mode')" :options="[{ value: false, label: m('traffic.readOnly') }, { value: true, label: m('traffic.write') }]" />
        <Seg v-model="prefs.hex" :label="m('traffic.format')" :disabled="!monitor" :why="m('traffic.monitorOnly')" :options="[{ value: false, label: m('traffic.text') }, { value: true, label: 'HEX' }]" />
        <span class="grow" />
        <SelectBox
          v-model="directions"
          :label="m('traffic.direction')"
          :width="76"
          :disabled="!monitor"
          :why="m('traffic.monitorOnly')"
          :options="[{ value: 'both', label: 'RX+TX' }, { value: 'rx', label: 'RX' }, { value: 'tx', label: 'TX' }]"
        />
        <SelectBox v-model="prefs.gapMs" :label="m('traffic.wrap')" :width="112" :disabled="!monitor" :why="m('traffic.monitorOnly')" :options="gaps" />
        <span class="set icons">
          <IconButton icon="clock" :label="m('traffic.timestamp')" :pressed="prefs.timestamp" :disabled="!monitor" :why="m('traffic.monitorOnly')" @click="prefs.timestamp = !prefs.timestamp" />
          <IconButton icon="copytime" :label="m('traffic.copyPrefix')" :pressed="prefs.copyPrefix" :disabled="!monitor" :why="m('traffic.monitorOnly')" @click="prefs.copyPrefix = !prefs.copyPrefix" />
          <IconButton icon="pause" :label="m('traffic.pause')" :pressed="paused" @click="paused = !paused" />
          <IconButton icon="clear" :label="m('traffic.clear')" @click="clear" />
          <IconButton icon="dl" :label="m('ui.download')" @click="download" />
        </span>
      </div>
      <div ref="termEl" class="term" @copy.capture="onCopy" />
      <div class="send">
        <SelectBox v-model="prefs.sendTo" :label="m('traffic.sendTo')" :width="112" :options="[{ value: 'serial', label: m('traffic.toSerial') }, { value: 'client', label: m('traffic.toUser') }]" />
        <Seg v-model="prefs.sendHex" :label="m('traffic.format')" :options="[{ value: false, label: m('traffic.text') }, { value: true, label: 'HEX' }]" />
        <TextBox v-model="input" class="input" mono :label="m('traffic.send')" :placeholder="prefs.sendHex ? '01 03 00 00 00 0A' : ''" :disabled="!canWrite" :why="whyNot" @keydown="onKey" />
        <SelectBox v-model="prefs.lineEnding" :label="m('traffic.ending')" :width="80" :disabled="prefs.sendHex" :why="m('traffic.textOnly')" :options="endings" />
        <Btn kind="primary" :disabled="!canWrite" :why="whyNot" @click="send">{{ m('traffic.send') }}</Btn>
      </div>
    </div>
    <aside class="info">
      <slot name="access">
        <Facts :title="m('serial.access')">
          <Fact :label="m('serial.networkPort')" :value="networkHost ? `${networkHost}:${bridge.tcpPort}` : bridge.tcpPort">
            <template #action><CopyButton :text="`${networkHost}:${bridge.tcpPort}`" :disabled="!networkHost" :why="m('tailscale.offline')" /></template>
          </Fact>
          <Fact :label="m('serial.localPort')" :value="bridge.localPort ? `127.0.0.1:${bridge.localPort}` : m('ui.off')">
            <template #action><CopyButton :text="`127.0.0.1:${bridge.localPort}`" :disabled="!bridge.localPort" :why="m('ui.off')" /></template>
          </Fact>
          <Fact v-if="serialSource(bridge.port)" :label="m('virtual.serial')" :value="virtualName(bridge.virtualPort) || (bridge.virtual && !bridge.virtualProblem ? m('virtual.creating') : m('ui.off'))">
            <template #action><CopyButton :text="bridge.virtualPort ?? ''" :disabled="!bridge.virtualPort" :why="m('ui.off')" /></template>
          </Fact>
          <Fact :label="m('serial.protocol')" :value="bridge.mode === 'rfc2217' ? 'RFC2217' : m('serial.rawTcp')" />
        </Facts>
      </slot>
      <Facts :title="m('serial.lines')">
        <Fact label="DTR"><SwitchBox v-model="dtr" :disabled="!canWrite || noLines" :why="noLines ? m('serial.rawOnly') : whyNot" /></Fact>
        <Fact label="RTS"><SwitchBox v-model="rts" :disabled="!canWrite || noLines" :why="noLines ? m('serial.rawOnly') : whyNot" /></Fact>
        <Fact label="Break"><Btn :disabled="!canWrite || noLines" :why="noLines ? m('serial.rawOnly') : whyNot" @click="command({ type: 'break' })">{{ m('traffic.send') }}</Btn></Fact>
      </Facts>
      <Facts :title="m('serial.totals')">
        <Fact :label="m('serial.rx')" :value="formatBytes(bridge.fromDevice)" />
        <Fact :label="m('serial.tx')" :value="formatBytes(bridge.toDevice)" />
        <Fact :label="m('traffic.missed')" :value="missedText" />
        <Fact :label="m('serial.viewers')" :value="bridge.viewers" />
      </Facts>
      <Facts :title="m('serial.adapter')">
        <Fact :label="m('serial.chip')" :value="adapter?.chip" />
        <Fact :label="m('serial.usbId')" :value="adapter?.vid ? `${adapter.vid}:${adapter.pid}` : ''" />
        <Fact :label="m('serial.serialNumber')" :value="adapter?.serialNumber" />
      </Facts>
    </aside>
  </div>
</template>

<style scoped>
.tools {
  gap: 6px;
}
.icons {
  gap: 2px;
}
.term {
  flex: 1;
  min-height: 200px;
  background: #101418;
  overflow: hidden;
  display: flex;
  align-items: center; /* 排不满一行的空隙上下平分 */
}
/* 留白放在 xterm 自己身上，它算行列数时才会扣除 */
.term :deep(.xterm) {
  flex: 1;
  min-width: 0;
  padding: 8px 0 8px var(--pad);
}
.term :deep(.xterm-viewport) {
  background: none; /* 默认是纯黑，会在留白处露出来 */
  overflow: hidden; /* xterm 6 的滚动条自己画，这一层没有内容可滚，默认却开着滚动，会露出两个箭头 */
}
/* 与页面的滚动条一样细、两头圆；能按住的仍是整个宽度 */
.term :deep(.xterm-scrollable-element > .scrollbar > .slider) {
  border: 4px solid transparent;
  border-radius: 7px;
  background-clip: padding-box;
}
.send {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 12px 8px var(--pad);
  flex: none;
}
.send .input {
  flex: 1 1 200px;
  --w: auto;
}
@container page (max-width: 860px) {
  .term {
    height: 320px;
    flex: none;
  }
}
</style>
