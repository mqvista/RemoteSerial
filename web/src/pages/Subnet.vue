<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import Group from '@/ui/Group.vue'
import Field from '@/ui/Field.vue'
import TextBox from '@/ui/TextBox.vue'
import Btn from '@/ui/Btn.vue'
import Tag from '@/ui/Tag.vue'
import { confirm, toast } from '@/ui/feedback'
import { api } from '@/api'
import type { InterfaceInfo, ProbeResult } from '@/api'
import { loadSubnets, subnetOf, subnets } from '@/stores/devices'
import { status } from '@/stores/status'
import { m } from '@/i18n/msg'

const props = defineProps<{ slug: string }>()
const router = useRouter()
const cidr = computed(() => subnetOf(props.slug))
const approved = computed(() => subnets.value.approved.includes(cidr.value))
const online = computed(() => status.value?.tailscale.state === 'Running')
const ifaces = ref<InterfaceInfo[]>([])
const iface = computed(() => ifaces.value.find((i) => i.cidr === cidr.value))
onMounted(async () => {
  void loadSubnets() // 批准是在 Tailscale 后台做的，打开时重新读一次
  try {
    ifaces.value = (await api.interfaces()).interfaces
  } catch {
    // 只是补充信息
  }
})

const target = ref('')
const testing = ref(false)
const result = ref<ProbeResult | null>(null)
watch(() => props.slug, () => (result.value = null))
async function test() {
  if (!target.value.trim()) return
  testing.value = true
  result.value = null
  try {
    result.value = await api.probe(target.value.trim())
  } catch (e) {
    toast.fail(e)
  } finally {
    testing.value = false
  }
}
async function stop() {
  if (!(await confirm(m('serial.stopSharing'), m('subnet.stopText', { subnet: cidr.value }), m('serial.stopSharing')))) return
  try {
    subnets.value = await api.setRoutes(subnets.value.advertised.filter((c) => c !== cidr.value))
    await router.replace({ name: 'overview' })
  } catch (e) {
    toast.fail(e)
  }
}
</script>

<template>
  <Page :title="cidr">
    <template #tag>
      <Tag :kind="approved ? 'ok' : 'warn'">{{ approved ? m('subnet.approved') : online ? m('subnet.waiting') : m('tailscale.offline') }}</Tag>
    </template>
    <template #actions><Btn @click="stop">{{ m('serial.stopSharing') }}</Btn></template>
    <Group :title="m('subnet.subnet')">
      <Field :label="m('subnet.interface')">{{ iface?.name ?? '–' }}</Field>
      <Field :label="m('subnet.localAddress')">{{ iface?.ip ?? '–' }}</Field>
    </Group>
    <Group :title="m('subnet.test')">
      <Field :label="m('subnet.target')">
        <TextBox v-model="target" :width="200" placeholder="192.168.10.10:502" @keydown.enter="test" />
        <Btn :busy="testing" :disabled="!target.trim()" :why="m('network.badAddress')" @click="test">{{ m('ui.test') }}</Btn>
      </Field>
      <Field :label="m('subnet.result')">
        <span v-if="result" :class="{ err: !result.ok }">{{ result.ok ? m('subnet.reached', { ms: result.latencyMs.toFixed(1) }) : result.err }}</span>
        <span v-else>–</span>
      </Field>
    </Group>
  </Page>
</template>
