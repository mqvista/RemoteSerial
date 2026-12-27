import type { InjectionKey, Ref } from 'vue'

/** 窄窗口里侧栏收起，由每页标题左侧的按钮打开。 */
export const menuKey: InjectionKey<{ narrow: Ref<boolean>; open: Ref<boolean>; show: () => void }> = Symbol('menu')
