<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SerialForm from '@/serial/SerialForm.vue'
import { useSerialDraft } from '@/serial/draft'
import { m } from '@/i18n/msg'

const router = useRouter()
const { draft, ports, busy, portsLoading, load, loadPorts, setPort, setByUSB, save } = useSerialDraft()
onMounted(() => load())

async function add() {
  const id = draft.value?.id
  if (id && (await save())) await router.replace({ name: 'serial', params: { id } })
}
</script>

<template>
  <Page :title="m('serial.addTitle')">
    <template v-if="draft">
      <SerialForm v-model="draft" :ports="ports" :loading="portsLoading" @port="setPort" @by-usb="setByUSB" @rescan="loadPorts" />
      <SaveBar dirty :busy="busy" :label="m('ui.add')" :revert-label="m('ui.cancel')" @save="add" @revert="router.back()" />
    </template>
  </Page>
</template>
