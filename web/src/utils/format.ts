import { ref } from 'vue'
import { locale } from '@/i18n'
import { m } from '@/i18n/msg'

/** 每几秒更新的当前时间，使用时长据此刷新。 */
const now = ref(Date.now())
window.setInterval(() => (now.value = Date.now()), 5000)

export function formatDuration(sec: number): string {
  if (sec < 60) return m('time.seconds', { count: Math.max(0, Math.floor(sec)) })
  const min = Math.floor(sec / 60)
  if (min < 60) return m('time.minutes', { count: min })
  const h = Math.floor(min / 60)
  if (h < 24) return m('time.hoursMinutes', { hours: h, minutes: String(min % 60).padStart(2, '0') })
  return m('time.daysHours', { days: Math.floor(h / 24), hours: h % 24 })
}

/** 从某一时刻到现在的时长；没有时刻时为空。 */
export function sinceText(at?: string): string {
  return at ? formatDuration((now.value - Date.parse(at)) / 1000) : ''
}

/** 过去的时刻：今天只写时间，其余写日期与时间。 */
export function formatWhen(at?: string | number | Date): string {
  if (!at) return ''
  const d = new Date(at)
  const today = d.toDateString() === new Date(now.value).toDateString()
  const time: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }
  return d.toLocaleString(locale.value, today ? time : { year: 'numeric', month: '2-digit', day: '2-digit', ...time })
}

/** 并列的几项连成一句，空的跳过。 */
export function listText(...parts: (string | false | undefined | null)[]): string {
  return parts.filter(Boolean).join(locale.value === 'zh-TW' ? '，' : ', ')
}

const systems: Record<string, string> = { windows: 'Windows', darwin: 'macOS', macos: 'macOS', linux: 'Linux', openwrt: 'OpenWrt', ios: 'iOS', android: 'Android' }
export const systemName = (os?: string) => (os ? (systems[os.toLowerCase()] ?? os) : '')

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`
}

/** 速率，如 11.3 KB/s。 */
export function formatRate(n?: number): string {
  return `${formatBytes(n ?? 0)}/s`
}
