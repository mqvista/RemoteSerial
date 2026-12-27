<script setup lang="ts">
// 登录：浏览器登录，或验证密钥。本机已装 Tailscale 的，打开「允许连入」时直接用它，不到这一步。
import { ref } from 'vue'
import { NQrCode } from 'naive-ui'
import Btn from '@/ui/Btn.vue'
import CopyButton from '@/ui/CopyButton.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import TextBox from '@/ui/TextBox.vue'
import { toast } from '@/ui/feedback'
import { api } from '@/api'
import type { TailscaleSnapshot } from '@/api'
import { refresh } from '@/stores/status'
import { m } from '@/i18n/msg'

const props = defineProps<{ snap: TailscaleSnapshot }>()
const busy = ref(false)
const form = ref({ authKey: '', hostname: props.snap.hostname, controlURL: props.snap.controlURL, tags: (props.snap.advertiseTags ?? []).join(', ') })

async function run(fn: () => Promise<unknown>) {
  busy.value = true
  try {
    await fn()
    await refresh()
  } catch (e) {
    toast.fail(e)
  } finally {
    busy.value = false
  }
}
const login = () =>
  run(async () => {
    await api.tailscaleLogin({
      authKey: form.value.authKey.trim(),
      hostname: form.value.hostname.trim(),
      controlURL: form.value.controlURL.trim(),
      tags: form.value.tags.split(/[,，;\s]+/).filter(Boolean),
    })
    form.value.authKey = ''
  })
</script>

<template>
  <Group :title="m('tailscale.browserLogin')">
    <Field :label="m('tailscale.loginLink')">
      <template v-if="snap.authURL">
        <a :href="snap.authURL" target="_blank" rel="noopener">{{ snap.authURL }}</a>
        <CopyButton :text="snap.authURL" />
      </template>
      <Btn v-else :busy="busy" @click="run(api.tailscaleLoginInteractive)">{{ m('tailscale.getLink') }}</Btn>
    </Field>
    <Field v-if="snap.authURL" :label="m('tailscale.qrCode')"><NQrCode :value="snap.authURL" :size="160" :padding="0" /></Field>
  </Group>
  <Group :title="m('tailscale.keyLogin')">
    <Field :label="m('tailscale.authKey')"><TextBox v-model="form.authKey" type="password" :width="360" placeholder="tskey-auth-…" autocomplete="new-password" @keydown.enter="login" /></Field>
    <template v-if="snap.backend === 'embedded'">
      <Field :label="m('tailscale.nodeName')"><TextBox v-model="form.hostname" /></Field>
    </template>
    <Field :label="m('tailscale.controlServer')"><TextBox v-model="form.controlURL" :width="360" :placeholder="m('tailscale.official')" /></Field>
    <Field :label="m('tailscale.tags')"><TextBox v-model="form.tags" :width="360" placeholder="tag:serial-agent" /></Field>
    <Field label=""><Btn kind="primary" :busy="busy" :disabled="!form.authKey.trim() && !snap.hasState" :why="m('tailscale.keyRequired')" @click="login">{{ m('session.login') }}</Btn></Field>
  </Group>
</template>
