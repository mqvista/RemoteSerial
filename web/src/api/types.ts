// REST API 与事件推送的数据结构，与 internal/web 的响应一一对应。
import type { MsgPayload } from '@/i18n/msg'

export interface TailscaleSnapshot {
  state: string
  hostname: string
  controlURL: string
  hasState: boolean
  ip?: string
  ipv6?: string
  dnsName?: string
  tailnet?: string
  loginName?: string
  tags?: string[]
  keyExpiry?: string
  advertiseTags?: string[]
  homeRelay?: string
  authURL?: string
  problem?: MsgPayload // 最近一次错误，或需要用户做的事
  since: string
  backend: 'embedded' | 'system'
  system?: SystemTailscale
}

// 系统自带 tailscale（OpenWrt 的 tailscale 套件）的检测结果。
export interface SystemTailscale {
  installed: boolean
  binary?: string
  serviceScript: boolean
  serviceEnabled: boolean
  daemonRunning: boolean
  socket: string
  socketOK: boolean
  version?: string
  firewallZone?: boolean
  pkgManager?: string
  installCommand?: string
  canManage: boolean
  servicePackage?: string
  luciApp?: boolean
  serviceInstallCommand?: string
  freeMB?: number
  needMB?: number
}

/** 编入程序的依赖；latest 是编译时已有的更新版本。 */
export interface Dependency {
  name: string
  version: string
  latest?: string
}

export type SystemAction = 'install' | 'start' | 'firewall' | 'service'

export interface SystemJob {
  action?: SystemAction
  running: boolean
  ok: boolean
  problem?: MsgPayload
  log: string
  started?: string
  finished?: string
}

export interface Identity {
  loginName: string
  displayName: string
  node: string
  tags?: string[]
}

export interface Peer {
  name: string
  hostName: string
  ip: string
  os: string
  online: boolean
  direct: boolean
  curAddr?: string
  relay?: string
  lastHandshake: string
  rxBytes: number
  txBytes: number
  address?: string // 运行着 rsagent 时，作为远端的地址
  remote?: string // 已保存为远端时的编号
}

export interface BridgeStatus {
  id: string
  name: string
  port: string
  resolvedPort: string
  tcpPort: number
  localPort?: number
  mode: string
  baud: number
  active: string // 不知道时为空
  paramsBy: string
  dtr: boolean
  rts: boolean
  enabled: boolean
  state: string
  deviceOpen: boolean
  viewers: number
  capture: CaptureStatus
  client?: string
  clientKind?: 'tailnet' | 'local' | 'remote'
  clientSince?: string
  fromDevice: number
  toDevice: number
  rateFromDevice?: number // 最近一秒的速率（字节/秒）
  rateToDevice?: number
  problem?: MsgPayload
  virtual?: boolean // 网络串口：另在本机给出虚拟串口
  virtualPort?: string
  virtualOpen?: boolean
  virtualProblem?: MsgPayload
}

export interface PortMatch {
  vid: string
  pid: string
  serial: string
}

export interface BridgeConfig {
  id: string
  name: string
  port: string // 网络串口为 rfc2217:// 或 socket:// 加主机:端口
  match?: PortMatch | null
  baud: number
  dataBits: number
  parity: string
  stopBits: number
  mode: string
  tcpPort: number
  localPort?: number
  clientPolicy: string
  idleTimeoutSec: number
  disconnectOnUnplug?: boolean // 设备拔出时断开客户端，设备不在时拒绝新连接
  openOnConnect?: boolean // 有客户端连上才打开串口
  virtual?: boolean // 网络串口：另在本机给出虚拟串口
  enabled: boolean
}

/** 可以逐个修改的几项（R-016）。 */
export type BridgeChange = Partial<Pick<BridgeConfig, 'name' | 'baud' | 'dataBits' | 'parity' | 'stopBits' | 'clientPolicy'>>

export interface BridgeView {
  config: BridgeConfig
  status?: BridgeStatus
}

export interface SerialPort {
  name: string
  isUSB: boolean
  vid?: string
  pid?: string
  serialNumber?: string
  chip?: string
  usedBy?: string
}

/** 一条端口转发（R-014）。 */
export interface ForwardConfig {
  id: string
  name: string
  protocol: ForwardProtocol
  target: string // 主机:端口
  port: number // 新增时 0 为自动选择
  enabled: boolean
}
export type ForwardProtocol = 'tcp' | 'udp'

export interface ForwardStatus extends ForwardConfig {
  state: 'off' | 'noChannel' | 'ready' | 'error'
  clients: number
  problem?: MsgPayload
}

/** 插在本机上、可以共享的 USB 设备（R-015）。 */
export interface UsbDevice {
  vid: string
  pid: string
  serial?: string
  bus: string // 所在的插口
  name: string
}
export interface UsbStatus extends UsbDevice {
  id: string
  enabled: boolean
  state: 'off' | 'absent' | 'ready' | 'used'
  problem?: MsgPayload
}
export interface DriverProgress {
  received: number
  total: number
  installing: boolean
}

export interface Status {
  host: string // 电脑名
  language?: string
  languageAuto?: boolean
  version: string
  commit: string
  mode: string
  platform: string // windows | darwin | linux | openwrt
  platformVersion?: string
  uptimeSec: number
  dataDir: string
  listen: string
  source?: string
  identity?: Identity
  tailscale: TailscaleSnapshot
  webPort: number
  bridges: BridgeStatus[]
  forwards: ForwardStatus[]
  usb: UsbStatus[]
  update: { available: boolean; latest?: string; downloaded?: string; applying?: string; percent?: number } // applying 为正在换成的版本
  access?: AccessStatus // 不可用时没有
  remotes: RemoteStatus[]
  virtualSerial: { supported: boolean; installed: boolean; optional: boolean; url?: string; installing?: DriverProgress } // optional：没有驱动也能建立，只是没有 DTR、RTS
  usbShare: { supported: boolean; installed: boolean; url?: string; installing?: DriverProgress } // 共享本机的 USB 设备
  usbUse: { supported: boolean; installed: boolean } // 使用远端的；驱动与虚拟串口相同
  firewallBlocks: boolean // 防火墙会拦住已开放的连接
}

export type Channel = 'tailscale' | 'tailcat' | 'direct'
export type ChannelState = 'off' | 'starting' | 'online' | 'error'

/** 被控端：Tailcat 与直连通道的设置与状态、授权、当前接入。 */
export interface AccessStatus {
  channels: {
    open?: boolean // 新设备不需授权
    tailscale: { enabled: boolean }
    tailcat: { enabled: boolean; derpMapURL?: string }
    direct: { enabled: boolean; bind?: string; port: number }
  }
  tailcat: { state: ChannelState; detail?: string; key?: string; region?: string }
  direct: { state: ChannelState; detail?: string; listen?: string; fingerprint?: string }
  pending: { id: string; name: string; channel: Channel; key?: string; since: string }[]
  grants: AccessGrant[]
  sessions: AccessSession[]
}

export interface AccessGrant {
  id: string
  name: string
  kind: 'key' | 'token'
  channel?: Channel // 令牌不限通道
  key?: string
  blocked?: boolean
  once?: boolean // 单次授权，断开后失效
  created: string
  lastSeen?: string
}

export interface AccessSession {
  id: string // 与授权的 id 相同；没有单独批准过的没有对应的授权
  name: string
  channel: Channel
  target: 'serial' | 'forward' | 'usb' | 'web' | 'watch'
  device?: string
  remote?: string
  relay?: string
  since: string
  count?: number // 端口转发：合成一条的连接数
}

export type RemoteState = 'off' | 'connecting' | 'online' | 'pairing' | 'refused' | 'offline'

/** 控制端：一台已保存的远端。 */
export interface RemoteStatus {
  id: string
  name: string
  channel: Channel
  address: string // 只供显示，不含秘密部分
  key?: string // 本机的指纹，与对方待批准列表中的核对
  hasToken: boolean
  enabled: boolean
  state: RemoteState
  problem?: MsgPayload
  since?: string
  rttMs?: number
  path: { addr?: string; relay?: string }
  info?: { name: string; version: string; os?: string; devices: RemoteDevice[]; forwards?: RemoteForwardInfo[]; usb?: RemoteUsbInfo[]; update?: 'remote' | 'package' | 'blocked' } // update：能不能远程升级，空为版本太旧
  forwards: RemoteForward[]
  updateTo?: string // 可以升级到的版本
  update?: { phase: 'preparing' | 'sending' | 'confirming' | 'done' | 'failed'; version?: string; sent?: number; total?: number; problem?: MsgPayload }
}

export interface RemoteDevice {
  kind: 'serial'
  id: string
  name: string
  port?: string
  params?: string
  user?: string
  code?: string // 现在不能使用的原因，见 locales 的 link 组
}

export interface RemoteForwardInfo {
  id: string
  name: string
  protocol: ForwardProtocol
  target: string
  code?: string
}

export interface RemoteUsbInfo {
  id: string
  name: string
  device: string // 厂商号:产品号
  code?: string
}

export interface RemoteForwardConfig {
  target: 'serial' | 'forward' | 'usb' | 'web'
  device?: string
  name?: string
  port: number // 0 为自动选择
  form?: 'control' | 'raw' | 'usbip' | ForwardProtocol // control 带波特率与控制线（RFC2217）；端口转发为它的协议
  enabled: boolean
  virtual?: boolean // 串口：另在本机给出虚拟串口，与本机端口各自开关；USB 设备：接到本机
}

export interface RemoteForward extends RemoteForwardConfig {
  listening: boolean
  clients: number
  problem?: MsgPayload
  virtualPort?: string
  virtualOpen?: boolean
  virtualProblem?: MsgPayload
}

export interface LogEntry {
  time: string
  level: string
  msg: string
  attrs?: string
}

export interface RouteStatus {
  advertised: string[]
  approved: string[]
}

export interface PingResult {
  type: string
  ok: boolean
  latencyMs: number
  endpoint?: string
  derp?: string
  peerRelay?: string
  nodeName?: string
  err?: string
}

export interface RegionLatency {
  id: number
  code: string
  name: string
  latencyMs: number
  preferred: boolean
}

export interface NetcheckReport {
  udp: boolean
  ipv4: boolean
  ipv6: boolean
  hardNAT?: boolean
  upnp?: boolean
  pmp?: boolean
  pcp?: boolean
  captivePortal?: boolean
  globalV4?: string
  globalV6?: string
  preferredDERP?: string
  regions: RegionLatency[]
  tookMs: number
}

export interface CaptureStatus {
  active: boolean
  base?: string
  started?: string
  rxBytes: number
  txBytes: number
}

export interface CaptureFile {
  name: string
  size: number
  modTime: string
}

export interface InterfaceInfo {
  name: string
  ip: string
  cidr: string
  hidden: boolean
}

export interface ProbeResult {
  target: string
  ok: boolean
  latencyMs: number
  localAddr?: string
  remoteAddr?: string
  err?: string
}

export interface Config {
  version: number
  listen: string
  logLevel: string
  tailscale: { hostname: string; controlURL: string; udpPort: number; webPort: number; advertiseRoutes: string[]; tags?: string[] }
  access: { lan?: boolean; names?: string[] }
  update: { url: string; autoCheck: boolean }
  bridges: BridgeConfig[]
}

export interface UpdateLatest {
  version: string
  notes?: string
  publishedAt?: string
  url: string
  sha256: string
  size: number
}

export interface UpdatePending {
  version: string
  file: string
  sha256: string
  size: number
  downloadedAt: string
}

export interface UpdateStatus {
  current: string
  platform: string
  url: string
  autoCheck: boolean
  checking: boolean
  lastCheck?: string
  available: boolean
  latest?: UpdateLatest
  downloading: boolean
  received: number
  total: number
  downloaded?: UpdatePending
  problem?: MsgPayload
  packageManager?: string // OpenWrt 上由套件管理器安装时为 opkg | apk，不在程序内替换
  upgradeCommand?: string
  installing?: boolean
}

export interface ProxyInfo {
  url: string // 密码显示为 ******，原样传回表示不变
  update: boolean
  tailscale: boolean
  backend: string
  system: boolean // Tailscale 代理写在系统 tailscaled 的服务脚本里（OpenWrt）
  systemHooked: boolean
  systemProblem?: MsgPayload
  packageHttpOnly: boolean
}

export interface SettingsUpdate {
  logLevel?: string
  listen?: string
  webPort?: number
  udpPort?: number
  hostname?: string
  controlURL?: string
  tags?: string[]
  updateURL?: string
  updateAutoCheck?: boolean
  names?: string[]
  language?: string
}

export interface SettingsResponse {
  config: Config
  restartRequired: boolean
  applied: string[]
  pending: string[]
}

export interface DeployStatus {
  os: string
  elevated: boolean
  exePath: string
  dataDir: string
  mode: string
  hasShell: boolean
  task: { supported: boolean; installed: boolean; runLevel?: string; command?: string }
  platform: string
  service: { supported: boolean; installed: boolean; running: boolean; enabled?: boolean; manager?: string; packaged?: string; binary?: string; detail?: string }
  firewall: { supported: boolean; installed: boolean; udpPort: number }
  webview2: { supported: boolean; installed: boolean; version?: string }
  usbip: { supported: boolean; installed: boolean; version?: string } // 虚拟串口的驱动
  usbShare: { supported: boolean; installed: boolean; version?: string } // Windows：共享 USB 设备用的 usbipd-win
  autoLogon: { supported: boolean; enabled: boolean; user?: string }
  app: { supported: boolean; bundle?: string; customData?: boolean } // 能否在这里卸载程序，只有 macOS
  loginItem?: { supported: boolean; enabled: boolean; bundle?: string; detail?: string }
}

export interface DeployResult {
  action: string
  ok: boolean
  problem?: MsgPayload
  time: string
}

export type DeployAction =
  | 'task-install'
  | 'task-remove'
  | 'service-install'
  | 'service-remove'
  | 'service-start'
  | 'service-stop'
  | 'service-restart'
  | 'firewall-add'
  | 'firewall-remove'
  | 'webview2-install'
  | 'usbip-install'
  | 'usbip-remove'
  | 'usbipd-install'
  | 'usbipd-remove'
  | 'login-enable'
  | 'login-disable'

export interface ConsoleInfo {
  port: number
  lan: boolean
  listen: string
  bind: string
  webPort: number
  passwordSet: boolean
  live: boolean
  problem?: MsgPayload // 已保存，但有一步没有做成
}
