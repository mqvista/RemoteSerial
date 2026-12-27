// 操作结果的短提示与确认框。放在模块里而不是组件里，任何地方都能直接调用。
import { reactive, ref } from 'vue'

export interface Toast {
  id: number
  kind: 'ok' | 'warn' | 'err'
  text: string
}
export const toasts = reactive<Toast[]>([])
let seq = 0

function push(kind: Toast['kind'], text: string, ms: number) {
  const id = ++seq
  toasts.push({ id, kind, text })
  if (toasts.length > 4) toasts.shift()
  window.setTimeout(() => dismiss(id), ms)
}
export function dismiss(id: number) {
  const i = toasts.findIndex((t) => t.id === id)
  if (i >= 0) toasts.splice(i, 1)
}

export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

export const toast = {
  ok: (text: string) => push('ok', text, 3000),
  warn: (text: string) => push('warn', text, 6000),
  fail: (e: unknown) => push('err', errorText(e), 8000),
}

export interface Question {
  title: string
  text: string // 后果，一句
  action: string // 与触发它的按钮同名
  danger: boolean
  answer: (yes: boolean) => void
}
export const question = ref<Question | null>(null)

/** 只用于不可逆或会中断使用的操作。 */
export function confirm(title: string, text: string, action: string, danger = true): Promise<boolean> {
  question.value?.answer(false)
  return new Promise((resolve) => {
    question.value = {
      title,
      text,
      action,
      danger,
      answer: (yes) => {
        question.value = null
        resolve(yes)
      },
    }
  })
}
