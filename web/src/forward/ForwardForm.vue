<script setup lang="ts">
// 新增与修改端口转发共用的表单。
import { ref, watch } from 'vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import Seg from '@/ui/Seg.vue'
import TextBox from '@/ui/TextBox.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { ProbeResult } from '@/api'
import type { ForwardDraft } from './draft'
import { m } from '@/i18n/msg'

defineProps<{ saved?: boolean }>() // 已保存的不能改协议
const f = defineModel<ForwardDraft>({ required: true })

const testing = ref(false)
const result = ref<ProbeResult | null>(null)
// 分开列出：合成一个数组的话，每次状态推送都算作变化，测试结果随即消失
watch([() => f.value.target, () => f.value.protocol], () => (result.value = null))
async function test() {
  testing.value = true
  result.value = null
  try {
    result.value = await api.probe(f.value.target.trim())
  } catch (e) {
    toast.fail(e)
  } finally {
    testing.value = false
  }
}
</script>

<template>
  <Group :title="m('subnet.target')">
    <Field :label="m('ui.name')"><TextBox v-model="f.name" :placeholder="f.target" /></Field>
    <Field :label="m('serial.protocol')">
      <Seg v-model="f.protocol" :disabled="saved" :why="m('forward.protocolFixed')" :options="[{ value: 'tcp', label: 'TCP' }, { value: 'udp', label: 'UDP' }]" />
    </Field>
    <Field :label="m('forward.target')">
      <TextBox v-model="f.target" placeholder="192.168.10.10:502" />
      <Btn :busy="testing" :disabled="f.protocol === 'udp' || !f.target.trim()" :why="f.protocol === 'udp' ? m('forward.onlyTcp') : m('forward.enterTarget')" @click="test">{{ m('ui.test') }}</Btn>
    </Field>
    <Field :label="m('subnet.result')">
      <span v-if="result" :class="{ err: !result.ok }">{{ result.ok ? m('subnet.reached', { ms: result.latencyMs.toFixed(1) }) : result.err }}</span>
      <span v-else>–</span>
    </Field>
  </Group>
  <Group :title="m('serial.access')">
    <Field :label="m('serial.networkPort')">
      <TextBox :model-value="f.port || ''" type="number" :width="96" :placeholder="m('ui.auto')" @update:model-value="f.port = Number($event) || 0" />
      <slot name="port" />
    </Field>
  </Group>
</template>
