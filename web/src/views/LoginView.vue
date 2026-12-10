<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { signIn } from '../session'
import { errorText } from '../lib/format'

const route = useRoute()
const router = useRouter()

const login = ref('admin')
const password = ref('')
const error = ref('')
const busy = ref(false)

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    await signIn(login.value.trim(), password.value)
    const next = typeof route.query.next === 'string' && route.query.next.startsWith('/') ? route.query.next : '/'
    await router.replace(next)
  } catch (err) {
    error.value = errorText(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="login-page">
    <section class="login-card">
      <div class="login-brand">
        <span class="brand-mark">mp</span>
        <span>main-panel</span>
      </div>
      <h1>Вход в панель</h1>
      <p class="muted">Релей Telegram Bot API. Один администратор, bcrypt, серверные сессии.</p>

      <form class="stack" @submit.prevent="submit">
        <label class="field">
          <span>Логин</span>
          <input v-model.trim="login" autocomplete="username" required autofocus />
        </label>
        <label class="field">
          <span>Пароль</span>
          <input v-model="password" type="password" autocomplete="current-password" required />
        </label>
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <button class="btn primary wide" type="submit" :disabled="busy">
          {{ busy ? 'Проверяю…' : 'Войти' }}
        </button>
      </form>
    </section>
  </div>
</template>
