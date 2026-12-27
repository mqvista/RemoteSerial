<script setup lang="ts">
import { computed, ref } from 'vue'
import Btn from '@/ui/Btn.vue'
import TextBox from '@/ui/TextBox.vue'
import { errorText } from '@/ui/feedback'
import { api } from '@/api'
import { needLogin, sessionInfo } from '@/stores/session'
import { m } from '@/i18n/msg'

// 从局域网打开时的登录页。LuCI 的「打开管理界面」带一次性令牌，不经过这里。
const password = ref('')
const busy = ref(false)
const error = ref('')
const passwordSet = computed(() => sessionInfo.value?.passwordSet ?? false)

async function submit() {
  if (!password.value) return
  busy.value = true
  error.value = ''
  try {
    await api.login(password.value)
    sessionInfo.value = await api.session()
    needLogin.value = false
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <main>
    <form @submit.prevent="submit">
      <h1><img src="/favicon.svg" alt="" width="28" height="28" />rsagent</h1>
      <TextBox v-model="password" type="password" :label="m('session.password')" :placeholder="m('session.password')" autocomplete="current-password" autofocus :disabled="!passwordSet" />
      <Btn submit kind="primary" :busy="busy" :disabled="!password">{{ m('session.login') }}</Btn>
      <p class="err" role="alert">{{ passwordSet ? error : m('session.noPassword') }}</p>
    </form>
  </main>
</template>

<style scoped>
main {
  min-height: 100dvh;
  display: grid;
  place-items: center;
  padding: 16px;
}
form {
  display: grid;
  gap: 10px;
  width: min(280px, 100%);
}
h1 {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 18px;
  color: var(--ink);
  margin-bottom: 6px;
}
p {
  min-height: 20px;
}
</style>
