// 新增与修改串口共用的草稿：默认值、可选的串口、USB 识别、保存。
import { computed, ref } from 'vue'
import { api } from '@/api'
import type { BridgeConfig, SerialPort } from '@/api'
import { netAddress, portName, serialSource } from '@/stores/devices'
import { refresh, status } from '@/stores/status'
import { errorText, toast } from '@/ui/feedback'
import { m } from '@/i18n/msg'

/** 可选的波特率，也可以自己输入。 */
export const BAUD_RATES = [1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1500000, 2000000]

export function useSerialDraft() {
  const configs = ref<BridgeConfig[]>([])
  const ports = ref<SerialPort[]>([])
  const draft = ref<BridgeConfig | null>(null)
  const saved = ref('')
  const busy = ref(false)
  const portsLoading = ref(false)
  const dirty = computed(() => JSON.stringify(draft.value) !== saved.value)

  function reset(c: BridgeConfig | null) {
    // 后端不输出为假的字段，补齐后开关才有选中的一项
    draft.value = c && { disconnectOnUnplug: false, openOnConnect: false, virtual: false, localPort: 0, ...JSON.parse(JSON.stringify(c)) }
    saved.value = JSON.stringify(draft.value)
  }

  async function loadPorts() {
    portsLoading.value = true
    try {
      ports.value = (await api.serialPorts()).ports
    } catch (e) {
      toast.fail(e)
    } finally {
      portsLoading.value = false
    }
  }

  /** 读取已保存的串口；id 为空时准备一个新的。 */
  async function load(id?: string) {
    try {
      configs.value = (await api.bridges()).bridges.map((b) => b.config)
    } catch (e) {
      toast.fail(e)
      return
    }
    if (id) {
      reset(configs.value.find((c) => c.id === id) ?? null)
      void loadPorts()
      return
    }
    await loadPorts()
    const ids = new Set(configs.value.map((c) => c.id))
    const used = new Set([...configs.value.flatMap((c) => [c.tcpPort, c.localPort]), ...(status.value?.forwards ?? []).filter((f) => f.protocol === 'tcp').map((f) => f.port)])
    let n = 1
    while (ids.has(`b${n}`)) n++
    let tcp = 2217
    while (used.has(tcp)) tcp++
    const free = ports.value.find((p) => !p.usedBy)
    reset({
      id: `b${n}`,
      name: '',
      port: free?.name ?? '',
      match: null,
      baud: 115200,
      dataBits: 8,
      parity: 'N',
      stopBits: 1,
      mode: 'rfc2217',
      tcpPort: tcp,
      localPort: 0,
      clientPolicy: 'replace',
      idleTimeoutSec: 0,
      disconnectOnUnplug: false,
      openOnConnect: false,
      virtual: false,
      enabled: true,
    })
  }

  const identity = (name: string) => {
    const p = ports.value.find((x) => x.name === name)
    return { vid: p?.vid ?? '', pid: p?.pid ?? '', serial: p?.serialNumber ?? '' }
  }
  // 换了串口时识别码跟着换，否则会一直找最初选的那个设备
  function setPort(name: string) {
    if (!draft.value) return
    draft.value.port = name
    if (draft.value.match && ports.value.find((p) => p.name === name)?.isUSB) draft.value.match = identity(name)
  }
  function setByUSB(on: boolean) {
    if (draft.value) draft.value.match = on ? identity(draft.value.port) : null
  }

  /** 保存草稿，成功返回 true。 */
  async function save(): Promise<boolean> {
    const d = draft.value
    if (!d) return false
    if (!d.port && !d.match) {
      toast.warn(m('serial.choosePort'))
      return false
    }
    const network = !!serialSource(d.port)
    if (network && !netAddress(d.port)) {
      toast.warn(m('address.empty'))
      return false
    }
    const up = (s?: string) => (s ?? '').trim().toUpperCase()
    const same = configs.value.find(
      (c) => c.id !== d.id && c.match?.serial && d.match?.serial && up(c.match.vid) === up(d.match.vid) && up(c.match.pid) === up(d.match.pid) && c.match.serial.trim() === d.match.serial.trim(),
    )
    if (same) {
      toast.warn(m('serial.sameDevice', { name: same.name || same.id }))
      return false
    }
    // 数字框清空时是空字符串，按 0 交给后端检查
    const clean: BridgeConfig = { ...d, name: d.name.trim() || (network ? netAddress(d.port) : portName(d.port)) || d.id, baud: Number(d.baud), tcpPort: Number(d.tcpPort) || 0, localPort: Number(d.localPort) || 0, idleTimeoutSec: Number(d.idleTimeoutSec) || 0 }
    return write([...configs.value.filter((c) => c.id !== d.id), clean], clean)
  }

  async function write(list: BridgeConfig[], keep: BridgeConfig | null): Promise<boolean> {
    busy.value = true
    try {
      configs.value = (await api.saveBridges(list.sort((a, b) => a.tcpPort - b.tcpPort))).bridges.map((b) => b.config)
      reset(configs.value.find((c) => c.id === keep?.id) ?? keep)
      await refresh()
      return true
    } catch (e) {
      toast.fail(new Error(errorText(e)))
      return false
    } finally {
      busy.value = false
    }
  }
  const remove = (id: string) => write(configs.value.filter((c) => c.id !== id), null)
  const revert = () => (draft.value = JSON.parse(saved.value))

  return { draft, ports, busy, dirty, portsLoading, load, loadPorts, setPort, setByUSB, save, remove, revert }
}
