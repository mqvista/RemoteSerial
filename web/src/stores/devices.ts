// 由状态得出界面上要说的话：一个串口现在怎样、谁在用、经哪个通道；一台远端、一个通道现在怎样。
import { ref } from 'vue'
import { api } from '@/api'
import type { BridgeStatus, Channel, ChannelState, ForwardStatus, RemoteStatus, RouteStatus, Status, TailscaleSnapshot, UsbStatus } from '@/api'
import { status } from './status'
import { m, payloadText } from '@/i18n/msg'

/** 显示用的串口名，去掉 /dev/ 前缀。 */
export const portName = (port?: string) => (port ?? '').replace(/^\/dev\//, '')
// 网络串口（R-017）写成 rfc2217://主机:端口；socket:// 只传原始数据，没有参数与控制线
const netSchemes = ['rfc2217://', 'socket://'] as const
export type SerialSource = '' | (typeof netSchemes)[number]
/** 串口的来源：网络串口为地址的开头，本机的为空。 */
export const serialSource = (port?: string): SerialSource => netSchemes.find((s) => port?.startsWith(s)) ?? ''
/** 网络串口的主机:端口。 */
export const netAddress = (port?: string) => (port ?? '').slice(serialSource(port).length)
export const isRaw = (port?: string) => serialSource(port) === 'socket://'
// 虚拟串口在 macOS 上是完整路径，界面只显示最后一段，全文在悬停提示与复制中
export const virtualName = (port?: string) => (port ?? '').replace(/^.*\//, '')

export const bridgeName = (b: { name: string; id: string }) => b.name || b.id
export const bridgePort = (b: BridgeStatus) => portName(b.resolvedPort || b.port)

export type SerialUse = 'stopped' | 'absent' | 'noChannel' | 'error' | 'used' | 'idle'

export function serialUse(b: BridgeStatus): SerialUse {
  if (!b.enabled) return 'stopped'
  if (b.client) return 'used'
  if (b.state === 'WaitingDevice') return 'absent'
  if (b.state === 'WaitingNetwork') return 'noChannel'
  if (b.state === 'Error') return 'error'
  return 'idle'
}

export function useText(b: BridgeStatus): string {
  const use = serialUse(b)
  return use === 'used' ? (b.client ?? '') : m(`serial.${use}`)
}

export const forwardName = (f: { name: string; target: string }) => f.name || f.target

/** 一条转发现在怎样；有连接时写条数。 */
export function forwardText(f: ForwardStatus): string {
  if (f.state === 'off') return m('serial.stopped')
  if (f.state === 'noChannel') return m('serial.noChannel')
  if (f.state === 'error') return m('serial.error')
  return f.clients ? m('forward.connections', { count: f.clients }) : m('serial.idle')
}

/** 正在使用一条转发的设备，以及它们经过的通道。 */
export function forwardUsers(f: ForwardStatus): { names: string; channels: string } {
  const all = status.value?.access?.sessions.filter((s) => s.target === 'forward' && s.device === f.id) ?? []
  const list = (v: string[]) => [...new Set(v)].join(', ')
  return { names: list(all.map((s) => s.name)), channels: list(all.map((s) => channelNames[s.channel]())) }
}

const usbStates = { off: 'serial.stopped', absent: 'serial.absent', ready: 'serial.idle', used: 'serial.used' } as const

/** 一个共享的 USB 设备现在怎样，谁在用。 */
export function usbUse(u: UsbStatus): { text: string; user: string; channel: string; since?: string } {
  const s = u.state === 'used' ? status.value?.access?.sessions.filter((x) => x.target === 'usb' && x.device === u.id).at(-1) : undefined
  return { text: m(usbStates[u.state]), user: s?.name ?? '', channel: s ? channelNames[s.channel]() : '', since: s?.since }
}

export const channelNames: Record<Channel, () => string> = {
  tailscale: () => 'Tailscale',
  tailcat: () => 'Tailcat',
  direct: () => m('channel.direct'),
}

/** 正在使用串口的人经过的通道与路径。 */
export function clientVia(b: BridgeStatus): { channel: string; path: string } | null {
  if (!b.client) return null
  if (b.clientKind === 'local') return { channel: m('serial.thisComputer'), path: '' }
  if (b.clientKind === 'tailnet') return { channel: 'Tailscale', path: '' }
  // 刚被替换的旧连接可能还没移除，取最新的一条
  const s = status.value?.access?.sessions.filter((x) => x.target === 'serial' && x.device === b.id).at(-1)
  return { channel: s ? channelNames[s.channel]() : '', path: s ? pathText(s.remote, s.relay) : '' }
}

/** 直接到达写对端地址，经中继写中继名。 */
export function pathText(addr?: string, relay?: string): string {
  if (relay) return m('channel.relay', { name: relay })
  return addr ? m('channel.directPath') : ''
}

export function channelStateText(s: ChannelState): string {
  return m(`channel.${s}`)
}
export const channelLight = (s: ChannelState) => (s === 'online' ? 'on' : s === 'error' ? 'bad' : 'off')

const tsOnline = (t?: TailscaleSnapshot) => t?.state === 'Running'
const tsAllowed = () => status.value?.access?.channels.tailscale.enabled !== false
export const tailscaleLight = (t?: TailscaleSnapshot) => (!tsAllowed() ? 'off' : tsOnline(t) ? 'on' : t?.state === 'Error' ? 'bad' : 'off')
const tsStates = {
  NotConfigured: 'tailscale.notConfigured',
  Starting: 'tailscale.starting',
  NeedsLogin: 'tailscale.needsLogin',
  NeedsMachineAuth: 'tailscale.needsApproval',
  Running: 'tailscale.running',
  Stopped: 'tailscale.stopped',
  Error: 'tailscale.error',
  NotInstalled: 'tailscale.notInstalled',
  NotRunning: 'tailscale.notRunning',
} as const
export function tailscaleStateText(t?: TailscaleSnapshot): string {
  const key = tsStates[t?.state as keyof typeof tsStates]
  return key ? m(key) : (t?.state ?? '')
}

/** 作为通道的状态：没有允许连入时，节点在线也算未开启。 */
export const tailscaleChannelText = (t?: TailscaleSnapshot) => (tsAllowed() ? tailscaleStateText(t) : m('channel.off'))

/** 本机在 tailnet 中的地址，对方填它就能连来。没有地址时为空。 */
export function tailnetAddress(s: Status | null): string {
  const host = s?.tailscale.dnsName || s?.tailscale.ip
  return s && host ? `ts://${host}:${s.webPort}` : ''
}

/** 远端的一个设备为什么用不了，由远端给出；能用或不知道时为空。 */
export function remoteCode(r: RemoteStatus, f: { target: string; device?: string }): string {
  const list = f.target === 'serial' ? r.info?.devices : f.target === 'forward' ? r.info?.forwards : f.target === 'usb' ? r.info?.usb : undefined
  return list?.find((d) => d.id === f.device)?.code ?? ''
}
/** 没有共享、没有接上或打不开：整行变灰。被别人占用的不算。 */
export const codeOff = (code?: string) => ['DEVICE_STOPPED', 'DEVICE_ABSENT', 'DEVICE_FAILED'].includes(code ?? '')
export function codeText(code?: string): string {
  if (code === 'DEVICE_STOPPED') return m('serial.stopped')
  if (code === 'DEVICE_ABSENT') return m('serial.absent')
  return code ? payloadText({ code: `link.${code}` }) : ''
}

export const remoteName = (r: RemoteStatus) => r.name || r.address
export function remoteStateText(r: RemoteStatus): string {
  return m(`remote.${r.state}`)
}

/** 经某个通道接入的控制端数量，同一台只算一次。 */
export function channelUsers(c: Channel): number {
  return new Set(status.value?.access?.sessions.filter((s) => s.channel === c).map((s) => s.id)).size
}

// ---- 经 Tailscale 共享的局域网段 ----
export const subnets = ref<RouteStatus>({ advertised: [], approved: [] })
export async function loadSubnets() {
  try {
    subnets.value = await api.routes()
  } catch {
    // Tailscale 未就绪或没有权限时保留上一次的内容
  }
}
/** 网段在网址里的写法。 */
export const subnetSlug = (cidr: string) => cidr.replace('/', '_')
export const subnetOf = (slug: string) => slug.replace('_', '/')
