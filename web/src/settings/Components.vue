<script setup lang="ts">
import { computed } from 'vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import { deploy, installDriver, removeDriver, removeShareTool, runDeploy, running } from './deploy'
import Uninstall from './Uninstall.vue'
import { status } from '@/stores/status'
import { m } from '@/i18n/msg'

const show = computed(() => deploy.value && (deploy.value.firewall.supported || deploy.value.webview2.supported || deploy.value.usbip.supported || deploy.value.autoLogon.supported || deploy.value.app.supported))
</script>

<template>
  <Group v-if="deploy && show" id="components" :title="m('deploy.components')">
    <Field v-if="deploy.firewall.supported" :label="m('deploy.firewall')">
      <span class="hold" :data-alt="deploy.firewall.installed ? m('deploy.notAdded') : m('deploy.added')" :class="{ err: status?.firewallBlocks }">{{ deploy.firewall.installed ? m('deploy.added') : m('deploy.notAdded') }}</span>
      <Btn :busy="running === 'firewall-add'" :disabled="!!running" @click="runDeploy('firewall-add')">{{ m('deploy.repair') }}</Btn>
      <Btn :busy="running === 'firewall-remove'" :disabled="!deploy.firewall.installed || !!running" :why="m('deploy.notAdded')" @click="runDeploy('firewall-remove')">{{ m('ui.remove') }}</Btn>
    </Field>
    <Field v-if="deploy.webview2.supported" label="WebView2">
      <span>{{ deploy.webview2.installed ? deploy.webview2.version || m('ui.installed') : m('ui.notInstalled') }}</span>
      <Btn v-if="!deploy.webview2.installed" :busy="running === 'webview2-install'" @click="runDeploy('webview2-install')">{{ m('ui.install') }}</Btn>
    </Field>
    <Field v-if="deploy.usbip.supported || deploy.usbip.installed" :label="m('virtual.driver')">
      <span class="hold" :data-alt="m('ui.notInstalled')">{{ deploy.usbip.installed ? deploy.usbip.version || m('ui.installed') : m('ui.notInstalled') }}</span>
      <Btn v-if="!deploy.usbip.installed" :alt="m('ui.uninstall')" :busy="running === 'usbip-install'" @click="installDriver('usbip-install')">{{ m('ui.install') }}</Btn>
      <Btn v-else :alt="m('ui.install')" :busy="running === 'usbip-remove'" @click="removeDriver">{{ m('ui.uninstall') }}</Btn>
    </Field>
    <Field v-if="deploy.usbShare.supported" :label="m('usb.shareTool')">
      <span class="hold" :data-alt="m('ui.notInstalled')">{{ deploy.usbShare.installed ? deploy.usbShare.version || m('ui.installed') : m('ui.notInstalled') }}</span>
      <Btn v-if="!deploy.usbShare.installed" :alt="m('ui.uninstall')" :busy="running === 'usbipd-install'" @click="installDriver('usbipd-install')">{{ m('ui.install') }}</Btn>
      <Btn v-else :alt="m('ui.install')" :busy="running === 'usbipd-remove'" @click="removeShareTool">{{ m('ui.uninstall') }}</Btn>
    </Field>
    <Field v-if="deploy.autoLogon.supported" :label="m('deploy.autoLogon')">{{ deploy.autoLogon.enabled ? deploy.autoLogon.user || m('ui.enabled') : m('ui.notEnabled') }}</Field>
    <Uninstall v-if="deploy.app.supported" />
  </Group>
</template>
