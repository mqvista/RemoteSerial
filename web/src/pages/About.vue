<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import Page from '@/ui/Page.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { Dependency } from '@/api'
import { status } from '@/stores/status'
import { deploy, loadDeploy } from '@/settings/deploy'
import { formatDuration, listText, systemName } from '@/utils/format'
import { locale } from '@/i18n'
import { m } from '@/i18n/msg'

const info = ref<{ version: string; commit: string; date: string; dependencies: Dependency[] } | null>(null)
onMounted(async () => {
  void loadDeploy(true)
  try {
    info.value = await api.version()
  } catch (e) {
    toast.fail(e)
  }
})
const built = computed(() => (info.value && !Number.isNaN(Date.parse(info.value.date)) ? new Date(info.value.date).toLocaleString(locale.value, { dateStyle: 'medium', timeStyle: 'short' }) : info.value?.date))
const system = computed(() => (status.value ? `${systemName(status.value.platform)} ${status.value.platformVersion ?? ''}`.trim() : ''))
</script>

<template>
  <Page :title="m('nav.about')">
    <div class="cols">
      <Facts :title="m('about.program')">
        <Fact :label="m('ui.version')" :value="info?.version" />
        <Fact :label="m('about.commit')" :value="info?.commit" />
        <Fact :label="m('about.built')" :value="built" />
        <Fact :label="m('about.uptime')" :value="status ? formatDuration(status.uptimeSec) : ''" />
        <Fact :label="m('ui.system')" :value="system" />
        <Fact :label="m('about.path')" :value="deploy?.exePath"><template #action><CopyButton :text="deploy?.exePath" :disabled="!deploy" /></template></Fact>
        <Fact :label="m('about.dataDir')" :value="status?.dataDir"><template #action><CopyButton :text="status?.dataDir" :disabled="!status" /></template></Fact>
      </Facts>
      <Facts :title="m('about.dependencies')">
        <Fact v-for="d in info?.dependencies" :key="d.name" :label="d.name">{{ listText(d.version, d.latest && m('about.newer', { version: d.latest })) }}</Fact>
      </Facts>
    </div>
  </Page>
</template>
