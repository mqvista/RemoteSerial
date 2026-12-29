<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Fact from '@/ui/Fact.vue'
import Facts from '@/ui/Facts.vue'
import SaveBar from '@/ui/SaveBar.vue'
import Tag from '@/ui/Tag.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import { channelForm } from '@/channel/form'
import Diagnosis from '@/tailscale/Diagnosis.vue'
import NodeSettings from '@/tailscale/NodeSettings.vue'
import Peers from '@/tailscale/Peers.vue'
import PeerTools from '@/tailscale/PeerTools.vue'
import SystemSetup from '@/tailscale/SystemSetup.vue'
import { status } from '@/stores/status'
import { tailnetAddress, tailscaleChannelText, tailscaleLight, tailscaleStateText } from '@/stores/devices'
import { formatWhen } from '@/utils/format'
import { m, payloadText } from '@/i18n/msg'

// 带二维码，只在需要登录时加载
const LoginPanel = defineAsyncComponent(() => import('@/tailscale/LoginPanel.vue'))

const props = defineProps<{ tab?: string }>()
const snap = computed(() => status.value?.tailscale)
const system = computed(() => snap.value?.backend === 'system')
const access = computed(() => status.value?.access)
const { form, dirty, busy, revert, save } = channelForm('tailscale', (c) => ({ enabled: !!c?.enabled }))
const running = computed(() => snap.value?.state === 'Running')
const tabs = computed(() => [
  { label: m('tailscale.overview'), to: { name: 'tailscale', params: { tab: '' } }, active: !props.tab },
  { label: m('tailscale.peers'), to: { name: 'tailscale', params: { tab: 'peers' } }, active: props.tab === 'peers' },
  { label: m('nav.settings'), to: { name: 'tailscale', params: { tab: 'settings' } }, active: props.tab === 'settings' },
])
const needsLogin = computed(() => {
  const s = snap.value?.state
  return system.value ? s === 'NeedsLogin' : s === 'NotConfigured' || s === 'NeedsLogin' || s === 'Error'
})
// 交给对方填在「以地址连接」里的地址
const address = computed(() => (running.value ? tailnetAddress(status.value) : ''))
const light = computed(() => tailscaleLight(snap.value))

// 状态与下方的步骤已经说明的，不再重复
const said = ['tailscale.openLink', 'tailscale.needsLogin', 'tailscale.localMissing', 'tailscale.localNotRunning', 'tailscale.noService']
const problem = computed(() => {
  const p = snap.value?.problem
  return p && !said.includes(p.code ?? '') ? payloadText(p) : ''
})
</script>

<template>
  <Page title="Tailscale" :tabs="tabs">
    <template #tag><Tag v-if="snap" :kind="light === 'on' ? 'ok' : light === 'bad' ? 'err' : ''">{{ tailscaleChannelText(snap) }}</Tag></template>
    <template #actions><PeerTools v-if="tab === 'peers'" /></template>
    <template v-if="snap">
      <Peers v-if="tab === 'peers'" />
      <NodeSettings v-else-if="tab === 'settings'" :snap="snap" />
      <div v-else class="split">
        <div class="mainc">
          <AlertBar v-if="problem" :kind="running ? 'info' : 'warn'">{{ problem }}</AlertBar>
          <Group v-if="access" :title="m('channel.incoming')">
            <Field :label="m('channel.allow')"><SwitchBox v-model="form.enabled" /></Field>
          </Group>
          <Group :title="m('channel.localAddress')">
            <Field :label="m('ui.address')"><span class="mono">{{ address || '–' }}</span><CopyButton :text="address" :disabled="!address" :why="tailscaleStateText(snap)" /></Field>
          </Group>
          <SystemSetup v-if="system" :snap="snap" />
          <LoginPanel v-if="needsLogin && access?.channels.tailscale.enabled !== false" :snap="snap" />
          <Diagnosis v-else :disabled="!running || system" :why="system ? m('tailscale.netcheckElsewhere') : tailscaleStateText(snap)" />
        </div>
        <aside class="info">
          <Facts :title="m('tailscale.node')">
            <Fact :label="m('tailscale.source')" :value="system ? m('tailscale.localFound') : m('tailscale.embedded')" />
            <Fact :label="m('ui.name')" :value="snap.dnsName?.split('.')[0] || snap.hostname">
              <template #action><CopyButton :text="snap.dnsName" :disabled="!snap.dnsName" :why="tailscaleStateText(snap)" /></template>
            </Fact>
            <Fact label="IPv4" :value="snap.ip">
              <template #action><CopyButton :text="snap.ip" :disabled="!snap.ip" :why="tailscaleStateText(snap)" /></template>
            </Fact>
            <Fact label="IPv6" :value="snap.ipv6">
              <template #action><CopyButton :text="snap.ipv6" :disabled="!snap.ipv6" :why="tailscaleStateText(snap)" /></template>
            </Fact>
            <Fact :label="m('tailscale.owner')" :value="snap.tags?.length ? snap.tags.join(', ') : snap.loginName" />
            <Fact label="Tailnet" :value="snap.tailnet" />
            <Fact :label="m('tailscale.keyExpiry')" :value="snap.keyExpiry ? formatWhen(snap.keyExpiry) : running ? m('ui.never') : ''" />
            <Fact :label="m('channel.relays')" :value="snap.homeRelay" />
            <Fact v-if="system" :label="m('ui.version')" :value="snap.system?.version" />
          </Facts>
        </aside>
      </div>
      <SaveBar v-if="access && !tab" :dirty="dirty" :busy="busy" @save="save" @revert="revert" />
    </template>
  </Page>
</template>
