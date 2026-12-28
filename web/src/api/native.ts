import type { DeployAction, DeployResult } from './types'

// ---- macOS 本机窗口桥接 ----
// 服务模式下 core 是后台守护进程，弹不出管理员授权框；在 RemoteSerial Agent 窗口里时，
// 需要授权的部署动作交给窗口所在的菜单栏程序执行。

type NativeBridge = { postMessage: (m: unknown) => void }
const nativeWaiting = new Map<number, (r: DeployResult) => void>()
let nativeSeq = 0

function nativeBridge(): NativeBridge | undefined {
  return (window as unknown as { webkit?: { messageHandlers?: { rsagent?: NativeBridge } } }).webkit?.messageHandlers?.rsagent
}

;(window as unknown as { __rsagentNativeDone: (id: number, r: DeployResult) => void }).__rsagentNativeDone = (id, r) => {
  nativeWaiting.get(id)?.(r)
  nativeWaiting.delete(id)
}

/** 当前页面是否在 macOS 的 RemoteSerial Agent 窗口里。 */
export function hasNativeDeploy(): boolean {
  return !!nativeBridge()
}

/** 经由本机窗口执行部署动作，会弹出系统的管理员授权框。 */
export function nativeDeploy(action: DeployAction | 'uninstall' | 'uninstall-data'): Promise<DeployResult> {
  const bridge = nativeBridge()
  if (!bridge) return Promise.reject(new Error('native bridge unavailable'))
  const id = ++nativeSeq
  return new Promise((resolve) => {
    nativeWaiting.set(id, resolve)
    bridge.postMessage({ id, action })
  })
}
