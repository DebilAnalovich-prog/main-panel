<script setup lang="ts">
import { useRoute } from 'vue-router'
import AppShell from './components/AppShell.vue'
import Toasts from './components/Toasts.vue'

const route = useRoute()
</script>

<template>
  <AppShell v-if="!route.meta.public">
    <router-view :key="route.fullPath" />
  </AppShell>
  <router-view v-else :key="route.fullPath" />
  <Toasts />
</template>
