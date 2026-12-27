import { t } from '@/i18n'

export function formatUptime(sec: number): string {
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (d > 0) return t('time.dhm', { d, h, m })
  if (h > 0) return t('time.hms', { h, m, s })
  return t('time.ms', { m, s })
}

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
