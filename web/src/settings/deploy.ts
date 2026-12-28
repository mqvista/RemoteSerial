// 部署动作与程序重启。动作可能换掉正在服务本页的进程：期间不报连接错误，重新连上后再读结果。
import { ref, watch } from 'vue'
import { api, hasNativeDeploy, nativeDeploy } from '@/api'
import type { DeployAction, DeployStatus } from '@/api'
import { connected, status } from '@/stores/status'
import { confirm, toast } from '@/ui/feedback'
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

/** 安装虚拟串口的驱动；取消，或失败而没有驱动就不能用时，返回 false。 */
export async function installDriver(): Promise<boolean> {
  const optional = !!status.value?.virtualSerial.optional
  if (!(await confirm(m('virtual.driver'), optional ? m('virtual.installApp') : m('virtual.installText'), m('ui.install'), !optional))) return false
  return (await runDeploy('usbip-install')) || optional
}

export async function removeDriver() {
  const text = status.value?.virtualSerial.optional ? m('virtual.removeApp') : m('virtual.removeText')
  if (await confirm(m('virtual.driver'), text, m('ui.uninstall'))) await runDeploy('usbip-remove')
}

export async function runDeploy(action: DeployAction): Promise<boolean> {
  running.value = action
  try {
    const st = deploy.value
    // macOS 服务模式下后台进程弹不出授权框，在本机窗口里时交给菜单栏程序执行
    const native = st?.os === 'darwin' && st.mode === 'service' && action.startsWith('service-') && hasNativeDeploy()
    const r = native ? { result: await nativeDeploy(action), status: st } : await api.deployAction(action)
    if (!r.result.ok) {
      toast.fail(r.result.problem ? payloadText(r.result.problem) : m('ui.failed'))
      return false
    }
    // 动作的回应里没有运行方式与是否带窗口，沿用原来的
    deploy.value = { ...r.status, mode: st?.mode ?? '', hasShell: st?.hasShell ?? false }
    if (switches.includes(action)) expectRestart(false)
    else void loadDeploy(true)
    return true
  } catch (e) {
    if (!switching.value) toast.fail(e)
    return false
  } finally {
    running.value = ''
  }
}
