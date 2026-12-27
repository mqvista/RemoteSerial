// 界面语言记在各自的浏览器里（R-009）。文字用 msg.ts 的 m()，它读取响应式的 locale，切换后自动刷新。
import { computed, ref, watch } from 'vue'

export type Locale = 'en' | 'zh-TW'
export const localeNames: Record<Locale, string> = { en: 'English', 'zh-TW': '正體中文' }

const STORAGE_KEY = 'rsagent.locale'
const known = (v: string | null): v is Locale => v === 'en' || v === 'zh-TW'

function saved(): Locale | '' {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    if (known(v)) return v
  } catch {
    // 隐私模式等情况下读不到，跟随浏览器
  }
  return ''
}

/** 用户选定的语言，空为跟随浏览器。 */
export const chosenLocale = ref<Locale | ''>(saved())
export const locale = computed<Locale>(() => chosenLocale.value || (navigator.language.toLowerCase().startsWith('zh') ? 'zh-TW' : 'en'))

watch(chosenLocale, (v) => {
  try {
    if (v) localStorage.setItem(STORAGE_KEY, v)
    else localStorage.removeItem(STORAGE_KEY)
  } catch {
    // 只在本次有效
  }
})
watch(locale, (l) => (document.documentElement.lang = l), { immediate: true })
