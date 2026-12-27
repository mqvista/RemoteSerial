// 全局状态：通过 /ws/events 接收推送，断开后退回轮询。由外壳启动，各页直接读。
import { ref } from 'vue'
import { api } from '@/api'
import type { Status } from '@/api'
import { needLogin } from '@/stores/session'

export const status = ref<Status | null>(null)
export const connected = ref(false)
export const error = ref('')

let ws: WebSocket | null = null
let running = false
let pollTimer: number | undefined
let reconnectTimer: number | undefined

function connect() {
  if (ws || !running) return
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const sock = new WebSocket(`${proto}://${location.host}/ws/events`)
  ws = sock
  sock.onopen = () => {
    connected.value = true
    error.value = ''
  }
  sock.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data)
      if (msg.type === 'status') status.value = msg.status
    } catch {
      // 忽略坏消息
    }
  }
  sock.onclose = () => {
    connected.value = false
    ws = null
    if (running) reconnectTimer = window.setTimeout(connect, 2000)
  }
  sock.onerror = () => sock.close()
}

/** 立即读一次状态。操作之后调用，不等下一次推送。 */
export async function refresh() {
  try {
    status.value = await api.status()
    error.value = ''
  } catch (e) {
    if (!needLogin.value) error.value = e instanceof Error ? e.message : String(e)
  }
}

export function startStatus() {
  if (running) return
  running = true
  void refresh()
  connect()
  pollTimer = window.setInterval(() => {
    if (!connected.value) void refresh()
  }, 5000)
}

export function stopStatus() {
  running = false
  window.clearInterval(pollTimer)
  window.clearTimeout(reconnectTimer)
  ws?.close()
  ws = null
}
