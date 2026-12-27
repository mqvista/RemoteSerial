<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import Page from '@/ui/Page.vue'
import AlertBar from '@/ui/AlertBar.vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import Modal from '@/ui/Modal.vue'
import SaveBar from '@/ui/SaveBar.vue'
import SelectBox from '@/ui/SelectBox.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import TextBox from '@/ui/TextBox.vue'
import Components from '@/settings/Components.vue'
import Startup from '@/settings/Startup.vue'
import Update from '@/settings/Update.vue'
import { loadDeploy, switching } from '@/settings/deploy'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { Config, ConsoleInfo, ProxyInfo } from '@/api'
import { status } from '@/stores/status'
import { chosenLocale, localeNames, type Locale } from '@/i18n'
import { m, payloadText } from '@/i18n/msg'

const route = useRoute()
const source = computed(() => status.value?.source)
const locales = computed(() => [{ value: '' as const, label: m('settings.followSystem') }, ...Object.entries(localeNames).map(([value, label]) => ({ value: value as Locale, label }))])
const levels = computed(() => [
  { value: 'debug', label: m('log.debug') },
  { value: 'info', label: m('log.info') },
  { value: 'warn', label: m('log.warn') },
  { value: 'error', label: m('log.error') },
])

/** 语言记在浏览器里；在本机上改时，托盘与命令行也跟着改。 */
async function setLocale(v: Locale | '' | undefined) {
  chosenLocale.value = v ?? ''
  if (source.value !== 'local') return
  try {
    await api.saveSettings({ language: v ?? '' }) // 空为跟随系统
  } catch (e) {
    toast.fail(e)
  }
}

// ---- 一份草稿，保存时只提交改过的部分 ----
const con = ref<ConsoleInfo | null>(null)
const prx = ref<ProxyInfo | null>(null)
interface Draft {
  logLevel: string
  updateURL: string
  autoCheck: boolean
  port: number | string
  lan: boolean
  names: string
  proxyURL: string
  proxyUpdate: boolean
  proxyTailscale: boolean
}
const saved = ref<Draft | null>(null)
const form = ref<Draft | null>(null)
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(saved.value))
const changed = (...keys: (keyof Draft)[]) => keys.some((k) => form.value?.[k] !== saved.value?.[k])
const restart = ref(false)
const busy = ref(false)

function fill(c: Config, k: ConsoleInfo, p: ProxyInfo) {
  con.value = k
  prx.value = p
  saved.value = { logLevel: c.logLevel, updateURL: c.update.url, autoCheck: c.update.autoCheck, port: k.port, lan: k.lan, names: (c.access.names ?? []).join(', '), proxyURL: p.url, proxyUpdate: p.update, proxyTailscale: p.tailscale }
  form.value = { ...saved.value }
}
const load = async () => fill(...(await Promise.all([api.settings(), api.consoleInfo(), api.proxy()])))
onMounted(async () => {
  void loadDeploy()
  try {
    await load()
    await nextTick()
    if (route.hash) document.querySelector(route.hash)?.scrollIntoView()
  } catch (e) {
    toast.fail(e)
  }
})

const pagePort = () => Number(location.port) || (location.protocol === 'https:' ? 443 : 80)
async function save() {
  const f = form.value
  if (!f || !con.value) return
  busy.value = true
  let moved = 0
  try {
    if (changed('logLevel', 'updateURL', 'autoCheck', 'names')) {
      const r = await api.saveSettings({ names: f.names.split(/[\s,;]+/).filter(Boolean), logLevel: f.logLevel, updateURL: f.updateURL.trim(), updateAutoCheck: f.autoCheck })
      restart.value ||= r.restartRequired
    }
    if (changed('proxyURL', 'proxyUpdate', 'proxyTailscale')) {
      const r = await api.setProxy({ url: f.proxyURL.trim(), update: f.proxyUpdate, tailscale: f.proxyTailscale })
      if (r.system) watchProxy(15)
    }
    // 端口放最后：改完本页的地址可能就失效了
    if (changed('port', 'lan')) {
      const old = con.value
      const r = await api.setConsole({ port: Number(f.port) || 0, lan: f.lan })
      if (r.problem) toast.warn(payloadText(r.problem))
      if (!r.live) restart.value = true
      const here = pagePort()
      if (r.live && r.port !== old.port && here === old.port) moved = r.port
      else if (r.live && r.webPort !== old.webPort && here === old.webPort) moved = r.webPort
    }
    if (moved) {
      // 会话 Cookie 不分端口，仍然有效
      location.href = `${location.protocol}//${location.hostname}:${moved}${location.pathname}`
      return
    }
    await load()
    toast.ok(m('ui.saved'))
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}

// 系统 tailscaled 的服务脚本在后台修改，期间轮询结果；它重启时经 Tailscale 来的连接会中断
let proxyTimer: number | undefined
const proxyPending = computed(() => !!prx.value?.system && !prx.value.systemProblem && (prx.value.tailscale && !!prx.value.url) !== prx.value.systemHooked)
function watchProxy(left: number) {
  window.clearTimeout(proxyTimer)
  if (left <= 0) return
  proxyTimer = window.setTimeout(async () => {
    try {
      const r = await api.proxy()
      if (prx.value) prx.value = { ...prx.value, systemHooked: r.systemHooked, systemProblem: r.systemProblem }
      if (!proxyPending.value) return
    } catch {
      // 继续等
    }
    watchProxy(left - 1)
  }, 2000)
}
onBeforeUnmount(() => window.clearTimeout(proxyTimer))
const proxyState = computed(() => {
  const p = prx.value
  if (!p) return ''
  if (p.systemProblem) return payloadText(p.systemProblem)
  if (proxyPending.value) return m('proxy.applying')
  return p.systemHooked ? m('proxy.applied') : ''
})

// ---- 局域网密码 ----
const editingPassword = ref(false)
const password = ref('')
async function savePassword(clear: boolean) {
  busy.value = true
  try {
    const r = await api.setPassword(clear ? '' : password.value)
    if (con.value) con.value.passwordSet = r.passwordSet
    editingPassword.value = false
  } catch (e) {
    toast.fail(e)
  } finally {
    password.value = ''
    busy.value = false
  }
}
</script>

<template>
  <Page :title="m('nav.settings')">
    <AlertBar v-if="switching">{{ m('deploy.restarting') }}</AlertBar>
    <AlertBar v-if="restart">{{ m('settings.restartNeeded') }}</AlertBar>
    <template v-if="form">
      <Group :title="m('settings.general')">
        <Field :label="m('settings.language')"><SelectBox :model-value="chosenLocale" :options="locales" :width="160" @update:model-value="setLocale" /></Field>
        <Field :label="m('settings.logLevel')"><SelectBox v-model="form.logLevel" :options="levels" :width="160" /></Field>
      </Group>
      <Startup />
      <Group :title="m('settings.console')">
        <Field :label="m('ui.port')"><TextBox v-model.number="form.port" type="number" :width="96" /></Field>
        <Field :label="m('settings.names')"><TextBox v-model="form.names" :width="360" placeholder="serial.example.com" /></Field>
        <Field :label="m('settings.lan')"><SwitchBox v-model="form.lan" :disabled="source === 'lan'" :why="m('settings.lanSelf')" /></Field>
        <Field :label="m('settings.lanPassword')">
          <span>{{ con?.passwordSet ? m('ui.set') : m('ui.notSet') }}</span>
          <Btn @click="editingPassword = true">{{ con?.passwordSet ? m('ui.change') : m('ui.setUp') }}</Btn>
          <Btn v-if="con?.passwordSet" kind="danger" :busy="busy" @click="savePassword(true)">{{ m('ui.clear') }}</Btn>
        </Field>
      </Group>
      <Group :title="m('proxy.proxy')">
        <Field :label="m('ui.address')"><TextBox v-model="form.proxyURL" :width="360" placeholder="socks5://host:port" /></Field>
        <Field :label="m('proxy.forUpdate')"><SwitchBox v-model="form.proxyUpdate" /></Field>
        <Field :label="m('proxy.forTailscale')">
          <SwitchBox v-model="form.proxyTailscale" />
          <span :class="{ err: prx?.systemProblem }">{{ proxyState }}</span>
        </Field>
      </Group>
      <Update v-model:auto-check="form.autoCheck" v-model:url="form.updateURL" />
      <Components />
      <SaveBar :dirty="dirty" :busy="busy" @save="save" @revert="form = { ...saved! }" />
    </template>
  </Page>
  <Modal v-if="editingPassword" :title="m('settings.lanPassword')" @close="editingPassword = false" @submit="savePassword(false)">
    <Field :label="m('session.password')"><TextBox v-model="password" type="password" autocomplete="new-password" autofocus /></Field>
    <template #actions>
      <Btn @click="editingPassword = false">{{ m('ui.cancel') }}</Btn>
      <Btn submit kind="primary" :busy="busy" :disabled="password.length < 8" :why="m('session.passwordShort', { count: 8 })">{{ m('ui.save') }}</Btn>
    </template>
  </Modal>
</template>
