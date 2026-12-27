// REST API 与事件推送的数据结构，与 internal/web 的响应一一对应。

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
  message?: string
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

/** 本机已安装的 Tailscale 的概况。 */
export interface LocalTailscale {
  online: boolean
  name?: string
  ip?: string
  version?: string
}

export type SystemAction = 'install' | 'start' | 'firewall' | 'service'

export interface SystemJob {
  action?: SystemAction
  running: boolean
  ok: boolean
  error?: string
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
  active: string
  paramsBy: string
  dtr: boolean
  rts: boolean
  enabled: boolean
  state: string
  deviceOpen: boolean
  viewers: number
  capture: CaptureStatus
  client?: string
  clientSince?: string
  fromDevice: number
  toDevice: number
  rateFromDevice?: number // 最近一秒的速率（字节/秒）
  rateToDevice?: number
  lastError?: string
}

export interface PortMatch {
  vid: string
  pid: string
  serial: string
}

export interface BridgeConfig {
  id: string
  name: string
  port: string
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
  enabled: boolean
}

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

export interface Status {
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
  accessWarning: boolean
  tailscale: TailscaleSnapshot
  webPort: number
  bridges: BridgeStatus[]
  update: { available: boolean; latest?: string; downloaded?: string; error?: string }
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
  access: { allowedLogins: string[]; lan?: boolean }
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
  error?: string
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
  systemError?: string
  packageHttpOnly: boolean
}

export interface SettingsUpdate {
  logLevel?: string
  allowedLogins?: string[]
  listen?: string
  webPort?: number
  udpPort?: number
  hostname?: string
  controlURL?: string
  tags?: string[]
  updateURL?: string
  updateAutoCheck?: boolean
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
  autoLogon: { supported: boolean; enabled: boolean; user?: string }
  loginItem?: { supported: boolean; enabled: boolean; bundle?: string; detail?: string }
}

export interface DeployResult {
  action: string
  ok: boolean
  message: string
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
  warning?: string
}
