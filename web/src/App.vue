<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import Shell from '@/layout/Shell.vue'
import Login from '@/pages/Login.vue'
import { api } from '@/api'
import { router } from '@/router'
import { needLogin, sessionInfo } from '@/stores/session'
import { status } from '@/stores/status'

// 先确认是否需要登录，再挂载主界面（主界面一挂载就会连 /ws/events）。
const ready = ref(false)
onMounted(async () => {
  try {
    const s = await api.session()
    sessionInfo.value = s
    needLogin.value = !s.authenticated
  } catch {
    // 连不上时照常显示主界面，由各页面提示错误
  }
  ready.value = true
  void tellWindow()
})

// 在程序自己的窗口里：内容画好后通知它，换掉等待画面（internal/shell/window_windows.go）。
async function tellWindow() {
  const host = window.chrome?.webview
  if (!host) return
  await router.isReady()
  if (!needLogin.value && !status.value) {
    await Promise.race([new Promise((done) => watch(status, done, { once: true })), new Promise((done) => setTimeout(done, 500))])
  }
  await nextTick()
  requestAnimationFrame(() => requestAnimationFrame(() => host.postMessage('ready')))
}
</script>

<template>
  <template v-if="ready">
    <Login v-if="needLogin" />
    <Shell v-else />
  </template>
</template>
