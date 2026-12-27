<script setup lang="ts">
// 登录后启动与系统服务。Windows 用计划任务，macOS 用登录项，两者对使用者是同一件事。
import { computed } from 'vue'
import Btn from '@/ui/Btn.vue'
import Field from '@/ui/Field.vue'
import Group from '@/ui/Group.vue'
import SwitchBox from '@/ui/SwitchBox.vue'
import { confirm } from '@/ui/feedback'
import { status } from '@/stores/status'
import { deploy, runDeploy, running, switching } from './deploy'
import { listText } from '@/utils/format'
import { m } from '@/i18n/msg'

const mac = computed(() => deploy.value?.os === 'darwin')
const login = computed(() => {
  const d = deploy.value
  if (!d) return null
  if (mac.value) return { on: !!d.loginItem?.enabled, able: !!d.loginItem?.supported, why: d.loginItem?.detail ?? '' }
  return d.task.supported ? { on: d.task.installed, able: true, why: '' } : null
})
const service = computed(() => deploy.value?.service)
const busy = computed(() => !!running.value || switching.value)
const setLogin = (on: boolean) => runDeploy(mac.value ? (on ? 'login-enable' : 'login-disable') : on ? 'task-install' : 'task-remove')

async function install() {
  if (!(await confirm(m('deploy.installService'), m('deploy.interrupts'), m('ui.install'), false))) return
  // 服务只负责后台，登录后仍要有菜单栏图标
  if (mac.value && login.value?.able && !login.value.on && !(await runDeploy('login-enable'))) return
  await runDeploy('service-install')
}
async function remove() {
  // 不再有服务，本机窗口会自己接着运行；没有窗口时要重新打开程序
  if (await confirm(m('deploy.removeService'), deploy.value?.hasShell ? m('deploy.interrupts') : m('deploy.removeText'), m('ui.uninstall'))) await runDeploy('service-remove')
}
async function stop() {
  if (await confirm(m('deploy.stopService'), status.value?.source === 'local' ? m('deploy.interrupts') : m('deploy.stopRemoteText'), m('ui.stop'))) await runDeploy('service-stop')
}
const serviceText = (running?: boolean) => {
  const s = service.value
  if (!s?.installed) return m('ui.notInstalled')
  return listText(running ? m('ui.running') : m('ui.stopped'), s.enabled === undefined ? '' : s.enabled ? m('deploy.bootOn') : m('deploy.bootOff'), s.packaged)
}
</script>

<template>
  <Group v-if="deploy && (login || service?.supported)" :title="m('deploy.startup')">
    <Field v-if="login" :label="m('deploy.atLogin')">
      <SwitchBox :model-value="login.on" :disabled="busy || !login.able" :why="login.why" @update:model-value="setLogin(!!$event)" />
      <span v-if="login.on && deploy.task.runLevel === 'Highest'">{{ m('deploy.asAdmin') }}</span>
    </Field>
    <Field v-if="service?.supported" :label="m('deploy.service')">
      <span class="hold" :data-alt="serviceText(!service.running)">{{ serviceText(service.running) }}</span>
      <Btn v-if="!service.installed" :busy="busy" @click="install">{{ m('ui.install') }}</Btn>
      <template v-else>
        <Btn v-if="service.running" :alt="m('ui.start')" :busy="busy" @click="stop">{{ m('ui.stop') }}</Btn>
        <Btn v-else :alt="m('ui.stop')" :busy="busy" @click="runDeploy('service-start')">{{ m('ui.start') }}</Btn>
        <Btn kind="danger" :busy="busy" @click="remove">{{ m('ui.uninstall') }}</Btn>
      </template>
      <span v-if="service.detail" class="err">{{ service.detail }}</span>
    </Field>
  </Group>
</template>
