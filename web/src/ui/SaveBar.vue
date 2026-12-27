<script setup lang="ts">
import Btn from './Btn.vue'
import { m } from '@/i18n/msg'

defineProps<{ dirty: boolean; busy?: boolean; label?: string; revertLabel?: string }>()
defineEmits<{ save: []; revert: [] }>()
</script>

<template>
  <div class="save">
    <Btn kind="primary" :disabled="!dirty" :why="m('ui.noChanges')" :busy="busy" @click="$emit('save')">{{ label ?? m('ui.save') }}</Btn>
    <Btn :disabled="!dirty" :why="m('ui.noChanges')" @click="$emit('revert')">{{ revertLabel ?? m('ui.revert') }}</Btn>
    <span class="grow" />
    <slot />
  </div>
</template>

<style scoped>
.save {
  position: sticky;
  bottom: 0;
  z-index: 1;
  background: #fff;
  border-top: 1px solid var(--line);
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  padding: 10px var(--pad) 10px calc(var(--pad) + 128px + var(--key) + 12px);
}
@container page (max-width: 600px) {
  .save {
    padding-left: var(--pad);
  }
}
</style>
