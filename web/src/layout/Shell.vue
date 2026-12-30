<script setup lang="ts">
// 外壳：左侧对象树，右侧当前对象的工作区。窄窗口里对象树收成抽屉。
import { computed, nextTick, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'
import TreeLink from './TreeLink.vue'
import MenuButton from '@/ui/MenuButton.vue'
import IconButton from '@/ui/IconButton.vue'
import Feedback from '@/ui/Feedback.vue'
import DriverInstall from '@/settings/DriverInstall.vue'
import UpdateMask from './UpdateMask.vue'
import { menuKey } from '@/ui/menu'
import { api } from '@/api'
import { needLogin, sessionInfo } from '@/stores/session'
import { startStatus, status, stopStatus } from '@/stores/status'
import { bridgeName, bridgePort, channelLight, codeOff, codeText, forwardName, forwardText, loadSubnets, portName, remoteCode, remoteName, remoteStateText, serialUse, subnets, subnetSlug, tailscaleLight, usbUse, useText, virtualName } from '@/stores/devices'
import { m } from '@/i18n/msg'

const route = useRoute()
onMounted(startStatus)
onBeforeUnmount(stopStatus)
watch(() => status.value?.tailscale.state, loadSubnets, { immediate: true })

const access = computed(() => status.value?.access)
const canLogout = computed(() => sessionInfo.value?.source === 'lan')
async function logout() {
  try {
    await api.logout()
  } finally {
    needLogin.value = true
  }
}

// ---- 窄窗口的抽屉 ----
const query = window.matchMedia('(max-width: 820px)')
const narrow = ref(query.matches)
const open = ref(false)
const side = ref<HTMLElement>()
let opener: HTMLElement | null = null

async function show() {
  opener = document.activeElement as HTMLElement | null
  open.value = true
  await nextTick() // 收起时不可聚焦
  side.value?.querySelector<HTMLElement>('[aria-current], a')?.focus({ preventScroll: true })
}
function hide() {
  if (!open.value) return
  open.value = false
  void nextTick(() => opener?.focus({ preventScroll: true }))
}
function onResize(e: MediaQueryListEvent) {
  hide()
  narrow.value = e.matches
}
// 按 Esc、点抽屉以外、选了一项都关
const onKey = (e: KeyboardEvent) => e.key === 'Escape' && hide()
const onPress = (e: PointerEvent) => open.value && !side.value?.contains(e.target as Node) && hide()
onMounted(() => {
  query.addEventListener('change', onResize)
  document.addEventListener('keydown', onKey)
  document.addEventListener('pointerdown', onPress)
})
onBeforeUnmount(() => {
  query.removeEventListener('change', onResize)
  document.removeEventListener('keydown', onKey)
  document.removeEventListener('pointerdown', onPress)
})
watch(() => route.fullPath, hide)
provide(menuKey, { narrow, open, show })
</script>

<template>
  <div class="app" :class="{ open }">
    <nav id="side" ref="side" class="side" :aria-label="m('nav.label')" :inert="narrow && !open" :role="narrow ? 'dialog' : undefined" :aria-modal="open || undefined">
      <b class="host clip" :title="status?.host">{{ status?.host }}</b>
      <div class="tree">
        <TreeLink :to="{ name: 'overview' }" icon="home" :label="m('nav.overview')" />

        <div class="sec">
          {{ m('nav.localDevices') }}
          <MenuButton
            icon="plus"
            :label="m('nav.addDevice')"
            :items="[
              { icon: 'serial', label: m('serial.serialPort'), to: { name: 'serial-new' } },
              { icon: 'forward', label: m('forward.portForwarding'), to: { name: 'forward-new' } },
              { icon: 'usb', label: m('usb.device'), to: { name: 'usb-new' }, disabled: !status?.usbShare.supported, why: m('usb.unsupported') },
              { icon: 'net', label: m('subnet.subnet'), to: { name: 'subnet-new' } },
            ]"
          />
        </div>
        <TreeLink
          v-for="b in status?.bridges"
          :key="b.id"
          :to="{ name: 'serial', params: { id: b.id } }"
          icon="serial"
          :label="bridgeName(b)"
          :meta="['stopped', 'absent', 'error'].includes(serialUse(b)) ? useText(b) : virtualName(b.virtualPort) || bridgePort(b)"
          :off="['stopped', 'absent', 'error'].includes(serialUse(b))"
        />
        <TreeLink
          v-for="f in status?.forwards"
          :key="f.id"
          :to="{ name: 'forward', params: { id: f.id } }"
          icon="forward"
          :label="forwardName(f)"
          :meta="['off', 'error'].includes(f.state) ? forwardText(f) : f.protocol.toUpperCase() + ' ' + f.port"
          :off="['off', 'error'].includes(f.state)"
        />
        <TreeLink
          v-for="u in status?.usb"
          :key="u.id"
          :to="{ name: 'usb', params: { id: u.id } }"
          icon="usb"
          :label="u.name"
          :meta="u.state === 'ready' ? u.vid + ':' + u.pid : usbUse(u).text"
          :off="u.state === 'off' || u.state === 'absent'"
        />
        <TreeLink v-for="c in subnets.advertised" :key="c" :to="{ name: 'subnet', params: { slug: subnetSlug(c) } }" icon="net" :label="c" />

        <div class="sec">
          {{ m('nav.remoteDevices') }}
          <RouterLink v-slot="{ navigate }" :to="{ name: 'remote-new' }" custom><IconButton icon="plus" :label="m('nav.addRemote')" @click="navigate" /></RouterLink>
        </div>
        <template v-for="r in status?.remotes" :key="r.id">
          <TreeLink
            :to="{ name: 'remote', params: { id: r.id } }"
            icon="pc"
            :label="remoteName(r)"
            :meta="r.state === 'online' ? (r.rttMs ? Math.max(1, Math.round(r.rttMs)) + ' ms' : '') : remoteStateText(r)"
            :off="r.state !== 'online'"
          />
          <TreeLink
            v-for="f in r.forwards.filter((x) => x.target !== 'web' && (x.enabled || x.virtual))"
            :key="r.id + f.device"
            kid
            :to="f.target === 'serial' && f.device ? { name: 'remote-serial', params: { id: r.id, device: f.device } } : { name: 'remote', params: { id: r.id } }"
            :icon="f.target === 'web' ? 'pc' : f.target"
            :label="f.name || f.device || ''"
            :meta="(r.state === 'online' && codeOff(remoteCode(r, f)) && codeText(remoteCode(r, f))) || virtualName(f.virtualPort) || (f.enabled ? ':' + f.port : '')"
            :off="r.state !== 'online' || codeOff(remoteCode(r, f))"
          />
        </template>

        <div class="sec">{{ m('nav.network') }}</div>
        <TreeLink :to="{ name: 'tailscale' }" :light="tailscaleLight(status?.tailscale)" label="Tailscale" />
        <TreeLink :to="{ name: 'tailcat' }" :light="channelLight(access?.tailcat.state ?? 'off')" label="Tailcat" />
        <TreeLink :to="{ name: 'direct' }" :light="channelLight(access?.direct.state ?? 'off')" :label="m('channel.direct')" />
        <TreeLink :to="{ name: 'access' }" icon="key" :label="m('nav.access')" :badge="access?.pending.length" />
      </div>
      <div class="foot">
        <RouterLink :to="{ name: 'settings' }" :title="status?.firewallBlocks ? m('deploy.firewallBlocks') : undefined">{{ m('nav.settings') }}<span v-if="status?.firewallBlocks" class="badge">1</span></RouterLink>
        <RouterLink :to="{ name: 'logs' }">{{ m('nav.logs') }}</RouterLink>
        <RouterLink :to="{ name: 'about' }">{{ m('nav.about') }}</RouterLink>
        <button v-if="canLogout" type="button" @click="logout">{{ m('session.logout') }}</button>
      </div>
    </nav>
    <main :inert="open"><RouterView /></main>
  </div>
  <DriverInstall />
  <Feedback />
  <UpdateMask />
</template>

<style scoped>
/* 侧栏贴着自己那一列的右边，列宽变化时它与右侧内容一起移动，像被推开 */
.app {
  --side: 248px;
  display: grid;
  grid-template-columns: var(--side) minmax(0, 1fr);
  height: 100dvh;
  overflow: clip;
  transition: grid-template-columns 0.32s cubic-bezier(0.2, 0, 0, 1);
}
main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  position: relative;
  container: page / inline-size;
}
.side {
  justify-self: end;
  width: var(--side);
  border-right: 1px solid var(--line);
  background: var(--soft);
  color: inherit;
  display: flex;
  flex-direction: column;
  min-height: 0;
}
/* 只写电脑名：图标与程序名已在窗口标题栏或浏览器标签上 */
.host {
  height: 48px;
  line-height: 48px;
  padding: 0 16px;
  flex: none;
  color: var(--ink);
  font-size: 14px;
  font-weight: 600;
}
.tree {
  overflow-y: auto;
  flex: 1;
  padding: 0 8px 12px;
}
.sec {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 28px;
  margin: 12px 0 2px;
  padding: 0 4px 0 8px;
  font-size: 12px;
  color: var(--dim);
}
.sec :deep(.ib) {
  width: 24px;
  height: 24px;
}
.foot {
  border-top: 1px solid var(--line);
  padding: 4px 8px;
  display: flex;
  gap: 2px;
  flex: none;
}
.foot > * {
  flex: 1 1 auto;
  min-width: 0;
  padding: 0 4px;
  border: 0;
  background: none;
  line-height: 32px;
  border-radius: 4px;
  text-align: center;
  color: inherit;
  text-decoration: none;
  cursor: pointer;
  white-space: nowrap;
}
.foot .badge {
  margin-left: 6px;
}
.foot > :hover {
  background: var(--hover);
}
.foot > .router-link-active {
  background: var(--ok-bg);
  color: var(--ok-d);
}
@media (max-width: 820px) {
  .app {
    grid-template-columns: 0 minmax(0, 1fr);
  }
  .app.open {
    grid-template-columns: var(--side) minmax(0, 1fr);
  }
  /* 展开时内容保持原宽，整体右移，不挤压 */
  main {
    width: 100vw;
  }
  main::after {
    content: '';
    position: absolute;
    inset: 0;
    background: rgb(0 0 0 / 0.35);
    opacity: 0;
    pointer-events: none;
    transition: opacity 0.32s cubic-bezier(0.2, 0, 0, 1);
  }
  .open main::after {
    opacity: 1;
  }
  .side {
    visibility: hidden;
    transition: visibility 0.32s;
  }
  .open .side {
    visibility: visible;
  }
}
</style>
