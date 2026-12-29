// tailnet 中的节点。运行着 rsagent 的由后台逐个询问得出，页面开着时才问。
import { onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, type Peer } from '@/api'
import { refresh, status } from '@/stores/status'
import { toast } from '@/ui/feedback'

/** 节点列表是否显示全部；默认只显示可以连接的。 */
export const showAll = ref(false)
/** 还在询问哪些节点运行着 rsagent。 */
export const searching = ref(false)
const asked = ref(0)
/** 立即重新询问全部节点。 */
export const searchAgain = () => asked.value++

export function usePeers() {
  const peers = ref<Peer[] | null>(null)
  let timer: number | undefined
  let gone = false

  async function load(again = false) {
    window.clearTimeout(timer)
    if (status.value?.tailscale.state !== 'Running') {
      peers.value = status.value ? [] : null
      searching.value = false
    } else {
      try {
        const r = await api.tailscalePeers(again)
        peers.value = r.peers.sort((a, b) => Number(!!b.address) - Number(!!a.address) || Number(b.online) - Number(a.online) || a.name.localeCompare(b.name))
        searching.value = r.searching
      } catch {
        // 节点刚停止时会失败，下一次再读
      }
    }
    if (!gone) timer = window.setTimeout(() => load(), searching.value ? 700 : 5000)
  }
  watch(() => status.value?.tailscale.state, () => load(), { immediate: true })
  watch(asked, () => {
    searching.value = true
    void load(true)
  })
  onBeforeUnmount(() => {
    gone = true
    window.clearTimeout(timer)
  })

  const router = useRouter()
  const connecting = ref('')
  /** 连接这台设备；已在远端列表中的直接打开。没有答复询问的也可以试，连不上的原因在远端页上。 */
  async function connect(p: Peer) {
    connecting.value = p.ip
    try {
      const id = p.remote ?? (await api.addRemote({ name: '', address: p.address ?? `ts://${p.name || p.ip}`, token: '' })).id
      await refresh()
      await router.push({ name: 'remote', params: { id } })
    } catch (e) {
      toast.fail(e)
    } finally {
      connecting.value = ''
    }
  }
  return { peers, connecting, connect }
}

export const peerName = (p: Peer) => p.name.split('.')[0] || p.hostName
