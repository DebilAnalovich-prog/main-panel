<script setup lang="ts">
import { useRouter } from 'vue-router'
import { session, signOut } from '../session'
import Icon from './Icon.vue'

const router = useRouter()

const links = [
  { to: '/', label: 'Боты', icon: 'bots' },
  { to: '/events', label: 'События', icon: 'events' },
  { to: '/audit', label: 'Аудит', icon: 'audit' },
  { to: '/tokens', label: 'API', icon: 'tokens' },
]

async function doLogout(): Promise<void> {
  await signOut()
  await router.push({ name: 'login' })
}
</script>

<template>
  <div class="shell">
    <aside class="sidebar">
      <router-link to="/" class="brand">
        <span class="brand-mark">mp</span>
        <span class="brand-name">main-panel</span>
      </router-link>

      <nav class="side-nav">
        <router-link v-for="link in links" :key="link.to" :to="link.to" class="side-link" active-class="on">
          <Icon :name="link.icon" />
          <span>{{ link.label }}</span>
        </router-link>
      </nav>

      <div class="side-foot">
        <div class="who" :title="session.user">
          <Icon name="key" :size="15" />
          <span>{{ session.user }}</span>
        </div>
        <button class="ghost small" type="button" @click="doLogout">Выйти</button>
      </div>
    </aside>

    <div class="content">
      <main class="page">
        <slot />
      </main>
    </div>
  </div>
</template>
