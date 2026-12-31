<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SelectBox from '@/ui/SelectBox.vue'
import Tag from '@/ui/Tag.vue'
import TextBox from '@/ui/TextBox.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import { channelForm } from '@/channel/form'
import { api } from '@/api'
import type { InterfaceInfo } from '@/api'
import { status } from '@/stores/status'
import { channelLight, channelStateText } from '@/stores/devices'
import { m } from '@/i18n/msg'

const router = useRouter()
const access = computed(() => status.value?.access)
const state = computed(() => access.value?.direct)
const { form, dirty, busy, revert, save } = channelForm(
  'direct',
  (c) => ({ enabled: !!c?.enabled, bind: c?.bind ?? '', port: (c?.port ?? 7891) as number | string }),
  (f) => ({ ...f, port: Number(f.port) || 0 }),
)

const ifaces = ref<InterfaceInfo[]>([])
onMounted(async () => {
  try {
    ifaces.value = (await api.interfaces()).interfaces
  } catch {
    // 只能选「全部」
  }
})
const binds = computed(() => {
  const list = ifaces.value.filter((i) => !i.hidden || i.ip === form.value.bind).map((i) => ({ value: i.ip, label: `${i.name} (${i.ip})` }))
  // 已保存的地址现在不在本机上，仍要看得到
  if (form.value.bind && !list.some((o) => o.value === form.value.bind)) list.push({ value: form.value.bind, label: form.value.bind })
  return [{ value: '', label: m('ui.all') }, ...list]
})

// 每次状态推送都重新读取，本机的 IP 变了才跟得上；读到之前保留原来的内容，不闪烁
const addresses = ref<string[]>([])
watch(
  state,
  async (now) => {
    if (now?.state !== 'online') {
      addresses.value = []
      return
    }
    try {
      const list = (await api.channelAddress('direct')).addresses
      if (state.value?.state === 'online') addresses.value = list
    } catch {
      // 通道刚关闭
    }
  },
  { immediate: true },
)
</script>

<template>
  <Page :title="m('channel.direct')">
    <template #tag><Tag v-if="state" :kind="channelLight(state.state) === 'on' ? 'ok' : state.state === 'error' ? 'err' : ''">{{ channelStateText(state.state) }}</Tag></template>
    <template #actions><Btn @click="router.push({ name: 'access', query: { token: 'new' } })">{{ m('access.newToken') }}</Btn></template>
    <AlertBar v-if="status && !access" kind="err">{{ m('access.unavailable') }}</AlertBar>
    <template v-if="access && state">
      <AlertBar v-if="state.state === 'error'" kind="err">{{ state.detail }}</AlertBar>
      <Group :title="m('channel.incoming')">
        <Field :label="m('channel.allow')"><SwitchBox v-model="form.enabled" /></Field>
        <Field :label="m('subnet.interface')"><SelectBox v-model="form.bind" :options="binds" /></Field>
        <Field :label="m('ui.port')"><TextBox v-model.number="form.port" type="number" :width="96" /></Field>
      </Group>
      <Group :title="m('channel.localAddress')">
        <Field :label="m('ui.address')">
          <span v-if="!addresses.length">–</span>
          <div v-else class="list">
            <div v-for="a in addresses" :key="a" class="set"><span class="mono clip" :title="a">{{ a }}</span><CopyButton :text="a" /></div>
          </div>
        </Field>
      </Group>
      <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="revert" />
    </template>
  </Page>
</template>

<style scoped>
.list {
  min-width: 0;
  max-width: 100%;
}
</style>
