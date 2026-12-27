import { computed, ref, watch, type Ref } from 'vue'
import { api, type AccessStatus } from '@/api'
import { refresh, status } from '@/stores/status'
import { toast } from '@/ui/feedback'
import { m } from '@/i18n/msg'

type Channels = Omit<AccessStatus['channels'], 'open'>

/** 一个通道的设置表单：别处改了设置时跟着更新，正在编辑的不动。 */
export function channelForm<K extends keyof Channels, F extends { enabled: boolean }>(name: K, read: (c?: Channels[K]) => F, write: (f: F) => object = (f) => f) {
  const current = computed(() => read(status.value?.access?.channels[name]))
  const form = ref({ ...current.value }) as Ref<F>
  const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(current.value))
  const revert = () => (form.value = { ...current.value })
  watch(current, (now, old) => JSON.stringify(form.value) === JSON.stringify(old) && (form.value = { ...now }))

  const busy = ref(false)
  async function run(fn: () => Promise<unknown>) {
    busy.value = true
    try {
      await fn()
      await refresh()
    } catch (e) {
      toast.fail(e)
    } finally {
      busy.value = false
    }
  }
  const save = () =>
    run(async () => {
      await api.setChannels({ [name]: write(form.value) })
      toast.ok(m('ui.saved'))
    })
  return { form, dirty, busy, revert, run, save }
}
