<script setup lang="ts">
// 不可用时用 why 给出原因，悬停可见。文字会在两种之间切换的，用 alt 给出另一种，宽度按长的预留。
defineProps<{ kind?: 'primary' | 'danger'; disabled?: boolean; busy?: boolean; why?: string; alt?: string; submit?: boolean }>()
</script>

<template>
  <button :type="submit ? 'submit' : 'button'" class="btn" :class="kind" :data-alt="alt" :disabled="disabled || busy" :aria-busy="busy" :title="disabled ? why : undefined"><slot /></button>
</template>

<style scoped>
.btn {
  height: var(--ctl);
  border: 1px solid var(--edge);
  background: #fff;
  color: var(--text);
  border-radius: 4px;
  padding: 0 12px;
  cursor: pointer;
  white-space: nowrap;
  flex: none;
}
.btn:hover {
  border-color: var(--ok);
  color: var(--ok-d);
}
.primary {
  background: var(--ok);
  border-color: var(--ok);
  color: #fff;
}
.primary:hover {
  background: var(--ok-d);
  color: #fff;
}
.danger {
  color: var(--err);
}
.danger:hover {
  border-color: var(--err);
  background: var(--err-bg);
  color: var(--err);
}
.btn:disabled {
  color: var(--off);
  border-color: var(--line);
  background: var(--soft);
  cursor: default;
  /* 很快就完成的操作不变灰，否则整排按钮闪一下；点击从一开始就不接受 */
  transition: color 0s 0.3s, border-color 0s 0.3s, background-color 0s 0.3s;
}
.btn[aria-busy='true'] {
  cursor: progress;
}
</style>
