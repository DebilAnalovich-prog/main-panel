<script setup lang="ts">
import { dismiss, toasts } from '../toast'
</script>

<template>
  <div class="toasts" aria-live="polite">
    <TransitionGroup name="toast">
      <div
        v-for="item in toasts"
        :key="item.id"
        class="toast"
        :class="item.kind"
        @click="dismiss(item.id)"
      >
        {{ item.text }}
      </div>
    </TransitionGroup>
  </div>
</template>
