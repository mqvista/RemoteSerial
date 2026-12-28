// 部署动作与程序重启。动作可能换掉正在服务本页的进程：期间不报连接错误，重新连上后再读结果。
import { ref, watch } from 'vue'
import { api, hasNativeDeploy, nativeDeploy } from '@/api'
import type { DeployAction, DeployStatus } from '@/api'
import { connected, status } from '@/stores/status'
import { confirm, errorText, toast } from '@/ui/feedback'
import { m, payloadText } from '@/i18n/msg'

export const deploy = ref<DeployStatus | null>(null)
export const running = ref<DeployAction | ''>('')
/** 正在等程序换进程或重启。 */
export const switching = ref(false)
let reload = false
let giveUp: number | undefined
const switches: DeployAction[] = ['service-install', 'service-start', 'service-stop', 'service-remove']

export async function loadDeploy(quiet = false) {
  try {
    deploy.value = await api.deployStatus()
  } catch (e) {
    if (!quiet && !switching.value) toast.fail(e)
  }
}

/** 之后程序会重启；fresh 表示换了新版本，连上后重载整页。 */
export function expectRestart(fresh: boolean, ms = 60000) {
  switching.value = true
  reload = fresh
  window.clearTimeout(giveUp)
  giveUp = window.setTimeout(settled, ms)
}
function settled() {
  if (!switching.value) return
  window.clearTimeout(giveUp)
  switching.value = false
  if (reload) window.location.reload()
  else void loadDeploy(true)
}
watch(connected, (now, old) => now && !old && settled())
watch(
  () => status.value?.mode,
  (now, old) => now && old && now !== old && settled(),
)

// 安装驱动的对话框，见 DriverInstall.vue
export const driverDialog = ref<{ phase: 'ask' | 'running' | 'failed'; problem: string; finish: (go: boolean) => void } | null>(null)

/** 安装虚拟串口的驱动。返回可不可以接着建立虚拟串口：没有驱动也能用的，失败或改用浏览器下载时也可以。 */
export function installDriver(): Promise<boolean> {
  driverDialog.value?.finish(false)
  return new Promise((resolve) => {
    // 页面重新载入前发起的还在进行时，直接接着显示
    const going = !!status.value?.virtualSerial.installing
    driverDialog.value = {
      phase: 'ask',
      problem: '',
      finish: (go) => {
        driverDialog.value = null
        resolve(go)
      },
    }
    if (going) void driverStart()
  })
}

const optional = () => !!status.value?.virtualSerial.optional

export async function driverStart() {
  const d = driverDialog.value
  if (!d || d.phase === 'running') return
  Object.assign(d, { phase: 'running', problem: '' })
  const problem = await deployProblem('usbip-install')
  if (driverDialog.value !== d) return // 已经取消
  if (problem === undefined) d.finish(true)
  else Object.assign(d, { phase: 'failed', problem: problem || m('ui.failed') })
}

export function driverClose() {
  const d = driverDialog.value
  if (!d || status.value?.virtualSerial.installing?.installing) return
  if (d.phase === 'running') cancelDownload()
  d.finish(d.phase === 'failed' && optional())
}

export function driverBrowser() {
  const d = driverDialog.value
  const url = status.value?.virtualSerial.url
  if (!d || !url) return
  if (window.chrome?.webview) window.chrome.webview.postMessage('download-driver')
  else window.open(url, '_blank', 'noopener')
  if (d.phase === 'running') cancelDownload()
  d.finish(optional())
}

function cancelDownload() {
  if (status.value) status.value.virtualSerial.installing = undefined // 不等推送，否则马上再打开时会当成还在下载
  void api.cancelDriver().catch(toast.fail)
}

export async function removeDriver() {
  const text = status.value?.virtualSerial.optional ? m('virtual.removeApp') : m('virtual.removeText')
  if (await confirm(m('virtual.driver'), text, m('ui.uninstall'))) await runDeploy('usbip-remove')
}

export async function runDeploy(action: DeployAction): Promise<boolean> {
  const problem = await deployProblem(action)
  if (problem) toast.fail(problem) // 空字符串是换进程时断开的连接，不报
  return problem === undefined
}

/** 执行动作，返回失败的原因；换进程时断开连接不算，返回空字符串。 */
async function deployProblem(action: DeployAction): Promise<string | undefined> {
  running.value = action
  try {
    const st = deploy.value
    // macOS 服务模式下后台进程弹不出授权框，在本机窗口里时交给菜单栏程序执行
    const native = st?.os === 'darwin' && st.mode === 'service' && action.startsWith('service-') && hasNativeDeploy()
    const r = native ? { result: await nativeDeploy(action), status: st } : await api.deployAction(action)
    if (!r.result.ok) {
      return r.result.problem ? payloadText(r.result.problem) : m('ui.failed')
    }
    // 动作的回应里没有运行方式与是否带窗口，沿用原来的
    deploy.value = { ...r.status, mode: st?.mode ?? '', hasShell: st?.hasShell ?? false }
    if (switches.includes(action)) expectRestart(false)
    else void loadDeploy(true)
    return undefined
  } catch (e) {
    return switching.value ? '' : errorText(e)
  } finally {
    running.value = ''
  }
}
