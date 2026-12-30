<script setup lang="ts" generic="T extends string | number">
// 可选可填的下拉框：串口名、波特率。全站只有它与二维码用 Naive UI。
import { NConfigProvider, NSelect, type SelectOption } from 'naive-ui'
import { m } from '@/i18n/msg'

defineProps<{ options: { value: T; label: string }[]; label: string; width?: number; loading?: boolean; placeholder?: string; disabled?: boolean; why?: string }>()
const emit = defineEmits<{ open: [] }>()
const value = defineModel<T | null>()
const theme = {
  InternalSelection: { border: '1px solid #d5d8de', paddingSingle: '0 26px 0 8px' },
  common: { primaryColor: '#18a058', primaryColorHover: '#18a058', primaryColorPressed: '#0c7a43', borderRadius: '4px', heightMedium: '28px', fontSizeMedium: '13px' },
}
</script>

<template>
  <NConfigProvider :theme-overrides="theme" class="combo" :style="{ '--w': (width ?? 280) + 'px' }" :title="disabled ? why : undefined">
    <NSelect
      :value="value"
      :options="options as unknown as SelectOption[]"
      filterable
      tag
      :loading="loading"
      :disabled="disabled"
      :placeholder="placeholder ?? ''"
      :input-props="{ 'aria-label': label }"
      :consistent-menu-width="false"
      @update:value="value = $event"
      @update:show="$event && emit('open')"
    >
      <template #empty>{{ m('ui.none') }}</template>
    </NSelect>
  </NConfigProvider>
</template>

<style scoped>
.combo {
  width: var(--w);
  max-width: 100%;
}
</style>
