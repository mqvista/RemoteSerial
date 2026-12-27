<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import SaveBar from '@/ui/SaveBar.vue'
import ForwardForm from '@/forward/ForwardForm.vue'
import { draftOf } from '@/forward/draft'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import { refresh } from '@/stores/status'
import { m } from '@/i18n/msg'

const router = useRouter()
const draft = ref(draftOf())
const busy = ref(false)
async function add() {
  if (!draft.value.target.trim()) return toast.warn(m('forward.enterTarget'))
  busy.value = true
  try {
    const { id } = await api.addForward(draft.value)
    await refresh()
    await router.replace({ name: 'forward', params: { id } })
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Page :title="m('forward.addTitle')">
    <ForwardForm v-model="draft" />
    <SaveBar dirty :busy="busy" :label="m('ui.add')" :revert-label="m('ui.cancel')" @save="add" @revert="router.back()" />
  </Page>
</template>
