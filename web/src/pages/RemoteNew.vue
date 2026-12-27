<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Group from '@/ui/Group.vue'
import Field from '@/ui/Field.vue'
import TextBox from '@/ui/TextBox.vue'
import SaveBar from '@/ui/SaveBar.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import { refresh } from '@/stores/status'
import { m } from '@/i18n/msg'

const router = useRouter()
const form = ref({ name: '', address: '', token: '' })
const busy = ref(false)
async function add() {
  busy.value = true
  try {
    const { id } = await api.addRemote({ name: form.value.name.trim(), address: form.value.address.trim(), token: form.value.token.trim() })
    await refresh()
    await router.replace({ name: 'remote', params: { id } })
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Page :title="m('remote.addTitle')">
    <Group :title="m('remote.remote')">
      <Field :label="m('remote.address')"><TextBox v-model="form.address" :width="420" mono autofocus @keydown.enter="add" /></Field>
      <Field :label="m('remote.token')"><TextBox v-model="form.token" type="password" :width="420" :placeholder="m('ui.optional')" autocomplete="new-password" @keydown.enter="add" /></Field>
      <Field :label="m('ui.name')"><TextBox v-model="form.name" :placeholder="m('ui.optional')" @keydown.enter="add" /></Field>
    </Group>
    <SaveBar :dirty="!!form.address.trim()" :busy="busy" :label="m('remote.connect')" :revert-label="m('ui.clear')" @save="add" @revert="form = { name: '', address: '', token: '' }" />
  </Page>
</template>
