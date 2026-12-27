<script setup lang="ts">
import IconButton from './IconButton.vue'
import { copyText } from './copy'
import { toast } from './feedback'
import { m } from '@/i18n/msg'

const props = defineProps<{ text?: string; load?: () => Promise<string>; disabled?: boolean; why?: string }>()

async function copy() {
  try {
    await copyText(props.load ? await props.load() : (props.text ?? ''))
    toast.ok(m('ui.copied'))
  } catch (e) {
    toast.fail(e)
  }
}
</script>

<template>
  <IconButton icon="copy" :label="m('ui.copy')" :disabled="disabled" :why="why" @click="copy" />
</template>
