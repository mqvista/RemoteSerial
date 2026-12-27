<script setup lang="ts">
// 外壳：左侧对象树，右侧当前对象的工作区。窄窗口里对象树收成抽屉。
import { computed, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'
import TreeLink from './TreeLink.vue'
import MenuButton from '@/ui/MenuButton.vue'
import IconButton from '@/ui/IconButton.vue'
import Feedback from '@/ui/Feedback.vue'
import { menuKey } from '@/ui/menu'
import { api } from '@/api'
import { needLogin, sessionInfo } from '@/stores/session'
import { startStatus, status, stopStatus } from '@/stores/status'
import { bridgeName, bridgePort, channelLight, loadSubnets, portName, remoteName, remoteStateText, serialUse, subnets, subnetSlug, tailscaleLight, useText } from '@/stores/devices'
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

function show() {
  opener = document.activeElement as HTMLElement | null
  open.value = true
  side.value?.showPopover()
  side.value?.querySelector<HTMLElement>('[aria-current], a')?.focus()
}
function hide() {
  if (!open.value) return
  open.value = false
  if (side.value?.matches(':popover-open')) side.value.hidePopover()
  opener?.focus()
}
function onResize(e: MediaQueryListEvent) {
  hide()
  narrow.value = e.matches
}
// popover="manual" 不会自己关闭：按 Esc、点抽屉以外、选了一项都关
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
  <div class="app">
    <nav id="side" ref="side" class="side" :aria-label="m('nav.label')" :popover="narrow ? 'manual' : undefined" :role="narrow ? 'dialog' : undefined" :aria-modal="open || undefined">
      <RouterLink to="/" class="brand">
        <img src="/favicon.svg" alt="" width="24" height="24" />
        <b class="clip" :title="status?.host">{{ status?.host || 'rsagent' }}</b>
      </RouterLink>
      <div class="tree">
        <TreeLink :to="{ name: 'overview' }" icon="home" :label="m('nav.overview')" />

        <div class="sec">
          {{ m('nav.localDevices') }}
          <MenuButton
            icon="plus"
            :label="m('nav.addDevice')"
            :items="[
              { icon: 'serial', label: m('serial.serialPort'), to: { name: 'serial-new' } },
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
          :meta="['stopped', 'absent', 'error'].includes(serialUse(b)) ? useText(b) : bridgePort(b)"
          :off="['stopped', 'absent', 'error'].includes(serialUse(b))"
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
            v-for="f in r.forwards.filter((x) => x.target === 'serial' && (x.enabled || x.virtual))"
            :key="r.id + f.device"
            kid
            :to="{ name: 'remote', params: { id: r.id } }"
            icon="serial"
            :label="f.name || f.device || ''"
            :meta="f.virtualPort || (f.enabled ? ':' + f.port : '')"
            :off="r.state !== 'online'"
          />
        </template>

        <div class="sec">{{ m('nav.network') }}</div>
        <TreeLink :to="{ name: 'tailscale' }" :light="tailscaleLight(status?.tailscale)" label="Tailscale" />
        <TreeLink :to="{ name: 'tailcat' }" :light="channelLight(access?.tailcat.state ?? 'off')" label="Tailcat" />
        <TreeLink :to="{ name: 'direct' }" :light="channelLight(access?.direct.state ?? 'off')" :label="m('channel.direct')" />
        <TreeLink :to="{ name: 'access' }" icon="key" :label="m('nav.access')" :badge="access?.pending.length" />
      </div>
      <div class="foot">
        <RouterLink :to="{ name: 'settings' }">{{ m('nav.settings') }}</RouterLink>
        <RouterLink :to="{ name: 'logs' }">{{ m('nav.logs') }}</RouterLink>
        <RouterLink :to="{ name: 'about' }">{{ m('nav.about') }}</RouterLink>
        <button v-if="canLogout" type="button" @click="logout">{{ m('session.logout') }}</button>
      </div>
    </nav>
    <main :inert="open"><RouterView /></main>
  </div>
  <Feedback />
</template>

<style scoped>
.app {
  display: grid;
  grid-template-columns: 248px minmax(0, 1fr);
  height: 100dvh;
}
main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  container: page / inline-size;
}
.side {
  border: 0;
  border-right: 1px solid var(--line);
  background: var(--soft);
  color: inherit;
  display: flex;
  flex-direction: column;
  min-height: 0;
}
.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 48px;
  padding: 0 16px;
  flex: none;
  text-decoration: none;
}
.brand b {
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
.foot > :hover {
  background: var(--hover);
}
.foot > .router-link-active {
  background: var(--ok-bg);
  color: var(--ok-d);
}
@media (max-width: 820px) {
  .app {
    grid-template-columns: minmax(0, 1fr);
  }
  .side {
    position: fixed;
    inset: 0 auto 0 0;
    margin: 0;
    padding: 0;
    width: min(280px, 86vw);
    height: 100dvh;
    max-height: none;
    display: none;
    translate: -100%;
    transition: translate 0.2s, overlay 0.2s allow-discrete, display 0.2s allow-discrete;
  }
  .side:popover-open {
    display: flex;
    translate: 0;
  }
  @starting-style {
    .side:popover-open {
      translate: -100%;
    }
  }
  .side::backdrop {
    background: rgb(0 0 0 / 0.35);
  }
}
</style>
