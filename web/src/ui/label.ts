// Field 把标签的 id 交给里面的控件，控件用 aria-labelledby 指过去，标签文字只写一次。
import { inject, provide, useId, type InjectionKey } from 'vue'

const key: InjectionKey<string> = Symbol('field-label')

export function provideLabel(): string {
  const id = useId()
  provide(key, id)
  return id
}

export function useLabel(): string | undefined {
  return inject(key, undefined)
}
