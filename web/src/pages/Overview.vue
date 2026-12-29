<script setup lang="ts">
import { computed } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import Page from '@/ui/Page.vue'
import SectionHead from '@/ui/SectionHead.vue'
import DataGrid, { type Column } from '@/ui/DataGrid.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import Icon from '@/ui/Icon.vue'
import CopyButton from '@/ui/CopyButton.vue'
import ChannelMark from '@/ui/ChannelMark.vue'
import type { IconName } from '@/ui/icons'
import { api } from '@/api'
import type { BridgeStatus, ForwardStatus, UsbStatus } from '@/api'
import { connected, error, status } from '@/stores/status'
import { bridgeName, bridgePort, channelLight, channelNames, channelStateText, channelUsers, clientVia, codeOff, codeText, forwardName, forwardText, forwardUsers, pathText, remoteCode, remoteName, serialUse, subnets, subnetSlug, tailnetAddress, tailscaleLight, tailscaleChannelText, usbUse, useText, virtualName } from '@/stores/devices'
import { formatRate, sinceText } from '@/utils/format'
import { m } from '@/i18n/msg'

const router = useRouter()
const access = computed(() => status.value?.access)
// 新设备不需授权，并且有通道开着
const unguarded = computed(() => {
  const c = access.value?.channels
  return !!c?.open && (c.tailscale.enabled || c.tailcat.enabled || c.direct.enabled)
})
const update = computed(() => status.value?.update)

interface Row {
  id: string
  icon: IconName
  name: string
  place: string
  params: string
  who: string
  channel: string
  since: string
  rx: string
  tx: string
  off: boolean
  idle: boolean
  to: RouteLocationRaw
}

function serialRow(b: BridgeStatus): Row {
  const use = serialUse(b)
  const used = use === 'used'
  return {
    id: b.id,
    icon: 'serial',
    name: bridgeName(b),
    place: bridgePort(b),
    params: b.active,
    who: useText(b),
    channel: clientVia(b)?.channel ?? '',
    since: sinceText(b.clientSince),
    rx: used ? formatRate(b.rateFromDevice) : '',
    tx: used ? formatRate(b.rateToDevice) : '',
    off: ['stopped', 'absent', 'error'].includes(use),
    idle: !used,
    to: { name: 'serial', params: { id: b.id } },
  }
}

function forwardRow(f: ForwardStatus): Row {
  const users = forwardUsers(f)
  const used = f.clients > 0
  return { id: f.id, icon: 'forward', name: forwardName(f), place: f.target, params: f.protocol.toUpperCase(), who: (used && users.names) || forwardText(f), channel: used ? users.channels : '', since: '', rx: '', tx: '', off: ['off', 'error'].includes(f.state), idle: !used, to: { name: 'forward', params: { id: f.id } } }
}

function usbRow(u: UsbStatus): Row {
  const use = usbUse(u)
  return { id: u.id, icon: 'usb', name: u.name, place: u.bus, params: `${u.vid}:${u.pid}`, who: use.user || use.text, channel: use.channel, since: sinceText(use.since), rx: '', tx: '', off: ['off', 'absent'].includes(u.state), idle: u.state !== 'used', to: { name: 'usb', params: { id: u.id } } }
}

const local = computed<Row[]>(() => [
  ...(status.value?.bridges ?? []).map(serialRow),
  ...(status.value?.forwards ?? []).map(forwardRow),
  ...(status.value?.usb ?? []).map(usbRow),
  ...subnets.value.advertised.map((c) => {
    const ok = subnets.value.approved.includes(c)
    return { id: c, icon: 'net' as const, name: c, place: m('subnet.subnet'), params: '', who: ok ? m('subnet.everyNode') : m('subnet.waiting'), channel: ok ? 'Tailscale' : '', since: '', rx: '', tx: '', off: false, idle: !ok, to: { name: 'subnet', params: { slug: subnetSlug(c) } } }
  }),
])

const remote = computed<Row[]>(() =>
  (status.value?.remotes ?? []).flatMap((r) =>
    r.forwards
      .filter((f) => f.target !== 'web' && (f.enabled || f.virtual))
      .map((f) => {
        const d = r.info?.devices.find((x) => x.id === f.device)
        const on = r.state === 'online'
        const code = remoteCode(r, f)
        return {
          id: r.id + '/' + f.device,
          icon: f.target as 'serial' | 'forward' | 'usb',
          name: f.name || f.device || '',
          place: remoteName(r),
          params: f.target === 'usb' ? (r.info?.usb?.find((x) => x.id === f.device)?.device ?? '') : f.target === 'forward' ? (f.form ?? '').toUpperCase() : (d?.params ?? ''),
          who: f.target === 'usb' ? '' : [f.virtual ? virtualName(f.virtualPort) : '', f.enabled ? `127.0.0.1:${f.port}` : ''].filter(Boolean).join(', '),
          channel: on ? channelNames[r.channel]() : m('remote.offline'),
          since: on && codeOff(code) ? codeText(code) : f.clients || f.virtualOpen ? m('serial.used') : '',
          rx: '',
          tx: '',
          off: !on || codeOff(code),
          idle: !on,
          to: f.target === 'serial' && f.device ? { name: 'remote-serial', params: { id: r.id, device: f.device } } : { name: 'remote', params: { id: r.id } },
        }
      }),
  ),
)

const columns = computed<Column<Row>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '20%', text: (r) => r.name },
  { key: 'place', title: m('ui.location'), width: '15%', text: (r) => r.place },
  { key: 'params', title: m('serial.params'), width: '11%', wide: true, text: (r) => r.params },
  { key: 'who', title: m('serial.user'), width: '13%', text: (r) => r.who },
  { key: 'channel', title: m('channel.channel'), width: '12%', text: (r) => r.channel },
  { key: 'since', title: m('ui.duration'), wide: true, text: (r) => r.since },
  { key: 'rx', title: m('serial.rx'), width: '92px', kind: 'num', wide: true, label: m('serial.rx'), text: (r) => r.rx },
  { key: 'tx', title: m('serial.tx'), width: '92px', kind: 'num', wide: true, label: m('serial.tx'), text: (r) => r.tx },
])
// 与上表同一套列宽，只换两列的含义
const remoteColumns = computed(() =>
  columns.value
    .filter((c) => c.key !== 'rx' && c.key !== 'tx')
    .map((c) => (c.key === 'place' ? { ...c, title: m('remote.remote') } : c.key === 'who' ? { ...c, title: m('remote.localPort') } : c.key === 'since' ? { ...c, title: m('ui.state') } : c)),
)

interface ChannelRow {
  id: string
  name: string
  light: 'on' | 'off' | 'bad'
  state: string
  path: string
  address: string
  users: number
  copy?: () => Promise<string>
}
const firstAddress = (c: 'tailcat' | 'direct') => async () => (await api.channelAddress(c)).addresses[0] ?? ''
const channels = computed<ChannelRow[]>(() => {
  const ts = status.value?.tailscale
  const a = access.value
  return [
    { id: 'tailscale', name: 'Tailscale', light: tailscaleLight(ts), state: tailscaleChannelText(ts), path: ts?.homeRelay ? pathText('', ts.homeRelay) : '', address: ts?.ip ?? '', users: channelUsers('tailscale'), copy: tailscaleLight(ts) === 'on' ? async () => tailnetAddress(status.value) : undefined },
    { id: 'tailcat', name: 'Tailcat', light: channelLight(a?.tailcat.state ?? 'off'), state: channelStateText(a?.tailcat.state ?? 'off'), path: a?.tailcat.region ? pathText('', a.tailcat.region) : '', address: a?.tailcat.key ?? '', users: channelUsers('tailcat'), copy: a?.tailcat.state === 'online' ? firstAddress('tailcat') : undefined },
    { id: 'direct', name: channelNames.direct(), light: channelLight(a?.direct.state ?? 'off'), state: channelStateText(a?.direct.state ?? 'off'), path: '', address: a?.direct.listen ?? '', users: channelUsers('direct'), copy: a?.direct.state === 'online' ? firstAddress('direct') : undefined },
  ]
})
const channelColumns = computed<Column<ChannelRow>[]>(() => [
  { key: 'name', title: m('ui.name'), width: '20%', text: (r) => r.name },
  { key: 'state', title: m('ui.state'), width: '15%', text: (r) => r.state },
  { key: 'path', title: m('channel.path'), width: '11%', wide: true, text: (r) => r.path },
  { key: 'address', title: m('channel.localAddress'), text: (r) => r.address },
  { key: 'users', title: m('channel.users'), width: '92px', kind: 'num', wide: true, label: m('channel.users'), text: (r) => r.users || '' },
  { key: 'act', title: '', width: '56px', kind: 'act' },
])
</script>

<template>
  <Page :title="m('nav.overview')">
    <AlertBar v-if="error" kind="err">{{ m('overview.unreachable') }}: {{ error }}</AlertBar>
    <AlertBar v-else-if="status && !connected" kind="info">{{ m('overview.reconnecting') }}</AlertBar>
    <AlertBar v-if="access?.pending.length">
      {{ m('overview.pending', { count: access.pending.length }) }}
      <template #action><Btn @click="router.push({ name: 'access' })">{{ m('ui.view') }}</Btn></template>
    </AlertBar>
    <AlertBar v-if="unguarded">
      {{ m('access.openBanner') }}
      <template #action><Btn @click="router.push({ name: 'access' })">{{ m('ui.view') }}</Btn></template>
    </AlertBar>
    <AlertBar v-if="status?.firewallBlocks">
      {{ m('deploy.firewallBlocks') }}
      <template #action><Btn @click="router.push({ name: 'settings', hash: '#components' })">{{ m('ui.view') }}</Btn></template>
    </AlertBar>
    <AlertBar v-if="update?.available" kind="info">
      {{ m('update.available', { version: update.latest ?? '' }) }}
      <template #action><Btn @click="router.push({ name: 'settings', hash: '#update' })">{{ m('ui.view') }}</Btn></template>
    </AlertBar>

    <SectionHead :title="m('nav.localDevices')" :count="local.length" />
    <DataGrid :label="m('nav.localDevices')" :columns="columns" :rows="local" :row-key="(r) => r.id" :off="(r) => r.off" :to="(r) => r.to" :empty="status ? m('ui.none') : ''">
      <template #lead="{ row }"><Icon :name="row.icon" /></template>
      <template #who="{ row }"><span :class="{ dim: row.idle }">{{ row.who }}</span></template>
      <template #channel="{ row }"><ChannelMark v-if="row.channel" :name="row.channel" state="on" /></template>
    </DataGrid>

    <SectionHead :title="m('nav.remoteDevices')" :count="remote.length" />
    <DataGrid :label="m('nav.remoteDevices')" :columns="remoteColumns" :rows="remote" :row-key="(r) => r.id" :off="(r) => r.off" :to="(r) => r.to" :empty="status ? m('ui.none') : ''">
      <template #lead="{ row }"><Icon :name="row.icon" /></template>
      <template #channel="{ row }"><ChannelMark v-if="row.channel" :name="row.channel" :state="row.idle ? 'off' : 'on'" /></template>
    </DataGrid>

    <SectionHead :title="m('channel.channels')" />
    <DataGrid :label="m('channel.channels')" :columns="channelColumns" :rows="channels" :row-key="(r) => r.id" :off="(r) => r.light === 'off'" :to="(r) => ({ name: r.id })">
      <template #name="{ row }"><ChannelMark :name="row.name" :state="row.light" /></template>
      <template #act="{ row }"><span class="set"><CopyButton :load="row.copy" :disabled="!row.copy" :why="row.state" /></span></template>
    </DataGrid>
  </Page>
</template>
