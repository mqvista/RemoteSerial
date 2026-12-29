<script setup lang="ts">
// 节点列表的工具：显示哪些节点，以及重新搜索。
import IconButton from '@/ui/IconButton.vue'
import Seg from '@/ui/Seg.vue'
import { status } from '@/stores/status'
import { tailscaleStateText } from '@/stores/devices'
import { searchAgain, searching, showAll } from './peers'
import { m } from '@/i18n/msg'
</script>

<template>
  <span class="set">
    <Seg v-model="showAll" :label="m('tailscale.peers')" :options="[{ value: false, label: m('tailscale.connectable') }, { value: true, label: m('ui.all') }]" />
    <IconButton icon="reset" :label="m('ui.refresh')" :disabled="searching || status?.tailscale.state !== 'Running'" :why="searching ? m('remote.searching') : tailscaleStateText(status?.tailscale)" @click="searchAgain" />
  </span>
</template>
