// 远端的一个串口现在的状态与设置，页面开着时定时向远端读取（R-016）。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api, type BridgeView } from '@/api'
import { status } from '@/stores/status'

export function useRemoteBridge(remote: () => string, device: () => string) {
  const view = ref<BridgeView>()
  const online = computed(() => status.value?.remotes.find((r) => r.id === remote())?.state === 'online')
  let timer: number | undefined
  let turn = 0 // 换了串口或已离开时，还没回来的结果作废

  async function load() {
    window.clearTimeout(timer)
    const mine = ++turn
    if (!online.value) return // 保留最后一次的内容，连上后再读
    try {
      const { bridges } = await api.bridges(remote())
      if (mine === turn) view.value = bridges.find((b) => b.config.id === device())
    } catch {
      // 刚断线；状态推送到达后停止
    }
    if (mine === turn) timer = window.setTimeout(load, 3000)
  }
  watch(
    [remote, device],
    () => {
      view.value = undefined
      void load()
    },
    { immediate: true },
  )
  watch(online, load)
  onBeforeUnmount(() => {
    turn++
    window.clearTimeout(timer)
  })
  return { view, online, load }
}
