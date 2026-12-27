// 与 core 的 REST API 对接。
import { payloadText, type MsgPayload } from '@/i18n/msg'
import { needLogin } from '@/stores/session'
import type { SessionInfo } from '@/stores/session'
import type {
  TailscaleSnapshot,
  SystemAction,
  SystemJob,
  Peer,
  BridgeConfig,
  BridgeView,
  SerialPort,
  Status,
  LocalTailscale,
  LogEntry,
  RouteStatus,
  PingResult,
  NetcheckReport,
  CaptureStatus,
  CaptureFile,
  InterfaceInfo,
  ProbeResult,
  Config,
  UpdateStatus,
  ProxyInfo,
  SettingsUpdate,
  SettingsResponse,
  DeployStatus,
  DeployResult,
  DeployAction,
  ConsoleInfo,
  Dependency,
} from './types'

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const r = await fetch(url, { cache: 'no-store', ...init })
  if (!r.ok) {
    let msg = `${r.status} ${r.statusText}`
    try {
      const body = await r.json()
      if (body?.code) msg = payloadText(body)
      else if (body?.error) msg = body.error
      if (r.status === 401 && body?.login) needLogin.value = true
    } catch {
      // 非 JSON 错误体
    }
    throw new Error(msg)
  }
  return (await r.json()) as T
}

function json(method: string, body: unknown): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
}

export const api = {
  session: () => request<SessionInfo>('/api/session'),
  login: (password: string) => request<{ authenticated: boolean }>('/api/session/login', json('POST', { password })),
  logout: () => request<{ authenticated: boolean }>('/api/session/logout', { method: 'POST' }),
  setPassword: (password: string) => request<{ passwordSet: boolean }>('/api/session/password', json('PUT', { password })),
  proxy: () => request<ProxyInfo>('/api/proxy'),
  setProxy: (p: { url: string; update: boolean; tailscale: boolean }) => request<ProxyInfo>('/api/proxy', json('PUT', p)),
  consoleInfo: () => request<ConsoleInfo>('/api/console'),
  setConsole: (u: { port?: number; lan?: boolean }) => request<ConsoleInfo>('/api/console', json('PUT', u)),
  version: () => request<{ version: string; commit: string; date: string; dependencies: Dependency[] }>('/api/version'),
  status: () => request<Status>('/api/status'),
  logs: (n = 500, level = 'debug') => request<{ entries: LogEntry[] }>(`/api/logs?n=${n}&level=${encodeURIComponent(level)}`),
  settings: () => request<Config>('/api/settings'),
  saveSettings: (u: SettingsUpdate) => request<SettingsResponse>('/api/settings', json('PUT', u)),
  interfaces: () => request<{ interfaces: InterfaceInfo[] }>('/api/network/interfaces'),
  probe: (target: string, timeoutMs = 3000) => request<ProbeResult>('/api/network/probe', json('POST', { target, timeoutMs })),
  deployStatus: () => request<DeployStatus>('/api/deploy/status'),
  deployAction: async (action: DeployAction) => {
    const r = await fetch(`/api/deploy/${action}`, { method: 'POST', cache: 'no-store' })
    const body = (await r.json()) as { result: DeployResult; status: DeployStatus; error?: string } & MsgPayload
    if (!r.ok && !body.result) throw new Error(body.code ? payloadText(body) : (body.error ?? `${r.status}`))
    return body
  },

  tailscaleStatus: () => request<TailscaleSnapshot>('/api/tailscale/status'),
  tailscaleLogin: (body: { authKey: string; hostname: string; controlURL: string; tags: string[] }) =>
    request<TailscaleSnapshot>('/api/tailscale/login', json('POST', body)),
  tailscaleStart: () => request<TailscaleSnapshot>('/api/tailscale/start', { method: 'POST' }),
  tailscaleStop: () => request<TailscaleSnapshot>('/api/tailscale/stop', { method: 'POST' }),
  tailscaleLogout: () => request<TailscaleSnapshot>('/api/tailscale/logout', { method: 'POST' }),
  tailscalePeers: () => request<{ peers: Peer[] }>('/api/tailscale/peers'),
  ping: (ip: string) => request<{ results: PingResult[] }>('/api/tailscale/ping', json('POST', { ip })),
  netcheck: () => request<NetcheckReport>('/api/tailscale/netcheck'),
  tailscaleLoginInteractive: () => request<TailscaleSnapshot>('/api/tailscale/login-interactive', { method: 'POST' }),
  setBackend: (backend: 'embedded' | 'system') => request<TailscaleSnapshot>('/api/tailscale/backend', json('PUT', { backend })),
  tailscaleLocal: () => request<LocalTailscale>('/api/tailscale/local'),
  systemAction: (action: SystemAction) => request<SystemJob>(`/api/tailscale/system/${action}`, { method: 'POST' }),
  systemJob: () => request<SystemJob>('/api/tailscale/system/job'),
  captureStart: (id: string) => request<{ base: string; capture: CaptureStatus }>(`/api/bridges/${encodeURIComponent(id)}/capture/start`, { method: 'POST' }),
  captureStop: (id: string) => request<{ capture: CaptureStatus }>(`/api/bridges/${encodeURIComponent(id)}/capture/stop`, { method: 'POST' }),
  captures: () => request<{ files: CaptureFile[] }>('/api/captures'),
  deleteCapture: (name: string) => request<unknown>(`/api/captures/${encodeURIComponent(name)}`, { method: 'DELETE' }),
  updateStatus: () => request<UpdateStatus>('/api/update/status'),
  updateCheck: () => request<UpdateStatus>('/api/update/check', { method: 'POST' }),
  updateDownload: () => request<UpdateStatus>('/api/update/download', { method: 'POST' }),
  updateCancel: () => request<UpdateStatus>('/api/update/cancel', { method: 'POST' }),
  updateClear: () => request<UpdateStatus>('/api/update/downloaded', { method: 'DELETE' }),
  updateApply: () => request<{ result: DeployResult }>('/api/update/apply', { method: 'POST' }),
  routes: () => request<RouteStatus>('/api/tailscale/routes'),
  setRoutes: (routes: string[]) => request<RouteStatus>('/api/tailscale/routes', json('PUT', { routes })),

  serialPorts: () => request<{ ports: SerialPort[] }>('/api/serial/ports'),
  bridges: () => request<{ bridges: BridgeView[] }>('/api/bridges'),
  saveBridges: (bridges: BridgeConfig[]) => request<{ bridges: BridgeView[] }>('/api/bridges', json('PUT', { bridges })),
  bridgeAction: (id: string, action: 'start' | 'stop' | 'kick') =>
    request<{ bridges: BridgeView[]; warning?: string }>(`/api/bridges/${encodeURIComponent(id)}/${action}`, { method: 'POST' }),
}
