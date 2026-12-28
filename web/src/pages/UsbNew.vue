<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Combo from '@/ui/Combo.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SaveBar from '@/ui/SaveBar.vue'
import TextBox from '@/ui/TextBox.vue'
import { installDriver } from '@/settings/deploy'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { UsbDevice } from '@/api'
import { refresh, status } from '@/stores/status'
import { m } from '@/i18n/msg'

const router = useRouter()
const devices = ref<UsbDevice[]>([])
const bus = ref('')
const name = ref('')
const busy = ref(false)
const loading = ref(false)
const chosen = computed(() => devices.value.find((d) => d.bus === bus.value))
const options = computed(() => devices.value.map((d) => ({ value: d.bus, label: `${d.name || m('usb.device')} (${d.vid}:${d.pid}, ${d.bus})` })))

async function load() {
  loading.value = true
  try {
    devices.value = (await api.usbDevices()).devices
    if (!chosen.value) bus.value = devices.value[0]?.bus ?? ''
  } catch (e) {
    toast.fail(e)
  } finally {
    loading.value = false
  }
}
onMounted(async () => {
  if (status.value && !status.value.usbShare.installed) {
    if (!(await installDriver('usbipd-install'))) return router.back()
    await refresh()
  }
  await load()
})

async function add() {
  busy.value = true
  try {
    const { id } = await api.addUsb({ bus: bus.value, name: name.value })
    await refresh()
    await router.replace({ name: 'usb', params: { id } })
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Page :title="m('usb.addTitle')">
    <Group :title="m('usb.device')">
      <Field :label="m('usb.connected')">
        <Combo :model-value="bus || null" :options="options" :label="m('usb.device')" :width="420" :loading="loading" @update:model-value="bus = String($event)" @open="load" />
      </Field>
      <Field :label="m('ui.name')"><TextBox v-model="name" :placeholder="chosen?.name" /></Field>
    </Group>
    <SaveBar :dirty="!!chosen" :busy="busy" :label="m('ui.add')" :revert-label="m('ui.cancel')" @save="add" @revert="router.back()" />
  </Page>
</template>
