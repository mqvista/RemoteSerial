// 新的文字入口（R-009）：文字来自仓库根目录的 locales/，键与参数的类型由 tools/i18n 生成。
// 旧的 t() 随界面重做逐步换掉。
import en from '../../../locales/en.json'
import zhTW from '../../../locales/zh-TW.json'
import { locale, type Locale } from './index'
import type { MessageParams } from './messages.gen'

export type MsgKey = keyof MessageParams

/** 后端发来的消息或错误；没有 code 时只有第三方的原始报错。 */
export interface MsgPayload {
  code?: string
  args?: Record<string, string | number>
  detail?: string
}

type Tree = { [k: string]: string | Tree }
const trees: Record<Locale, Tree> = { en, 'zh-TW': zhTW }

function lookup(tree: Tree, key: string): string | undefined {
  let v: string | Tree | undefined = tree
  for (const part of key.split('.')) v = typeof v === 'object' ? v[part] : undefined
  return typeof v === 'string' ? v : undefined
}

function render(key: string, args?: Record<string, string | number>): string {
  const s = lookup(trees[locale.value], key) ?? lookup(en, key) ?? key
  return args ? s.replace(/\{(\w+)\}/g, (m, name: string) => (name in args ? String(args[name]) : m)) : s
}

/** 取一条文字。键不存在、少传或多传参数时编译不过。 */
export function m<K extends MsgKey>(key: K, ...args: MessageParams[K] extends undefined ? [] : [MessageParams[K]]): string {
  return render(key, args[0] as Record<string, string | number> | undefined)
}

/** 显示后端发来的内容，第三方的原始报错接在后面。 */
export function payloadText(p: MsgPayload): string {
  return [p.code && render(p.code, p.args), p.detail].filter(Boolean).join(': ')
}
