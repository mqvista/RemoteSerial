<script setup lang="ts">
// 卸载 macOS 上的程序。由本机窗口所在的菜单栏程序执行，成功后它随即退出，所以没有完成的画面。
import { computed, ref } from 'vue'
import { hasNativeDeploy, nativeDeploy } from '@/api'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Modal from '@/ui/Modal.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import { errorText, toast } from '@/ui/feedback'
import { m, payloadText } from '@/i18n/msg'
import { deploy, running, switching } from './deploy'

const app = computed(() => deploy.value?.app)
const why = computed(() => (!hasNativeDeploy() ? m('deploy.onlyWindow') : !app.value?.bundle ? m('deploy.noApp') : ''))
const open = ref(false)
const data = ref(false)
const busy = ref(false)

function ask() {
  data.value = false
  open.value = true
}
async function start() {
  if (busy.value) return
  busy.value = true
  try {
    const r = await nativeDeploy(data.value ? 'uninstall-data' : 'uninstall')
    if (!r.ok) toast.fail(r.problem ? payloadText(r.problem) : m('ui.failed'))
  } catch (e) {
    toast.fail(errorText(e))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Field :label="m('deploy.program')">
    <span>{{ app?.bundle }}</span>
    <Btn kind="danger" :disabled="!!why || !!running || switching" :why="why" @click="ask">{{ m('ui.uninstall') }}</Btn>
  </Field>
  <Modal v-if="open" :title="m('deploy.uninstall')" :width="460" :locked="busy" @close="open = false" @submit="start">
    <p>{{ m('deploy.uninstallText') }}</p>
    <label class="data">
      <SwitchBox v-model="data" :label="m('deploy.uninstallData')" :disabled="busy || app?.customData" :why="app?.customData ? m('deploy.customData', { path: deploy?.dataDir ?? '' }) : ''" />
      <span>{{ m('deploy.uninstallData') }}</span>
    </label>
    <template #actions>
      <Btn autofocus :disabled="busy" @click="open = false">{{ m('ui.cancel') }}</Btn>
      <Btn submit kind="danger" :busy="busy">{{ m('ui.uninstall') }}</Btn>
    </template>
  </Modal>
</template>

<style scoped>
.data {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 14px;
}
</style>
