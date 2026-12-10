<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { createToken, deleteToken, listTokens, type ApiToken } from '../api'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import { errorText, formatDate } from '../lib/format'
import { toast } from '../toast'

const tokens = ref<ApiToken[]>([])
const loading = ref(true)
const name = ref('')
const busy = ref(false)
const newToken = ref('')
const showToken = ref(false)
const revokeTarget = ref<ApiToken | null>(null)
const revoking = ref(false)

async function load(): Promise<void> {
  loading.value = true
  try {
    tokens.value = await listTokens()
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    loading.value = false
  }
}

async function create(): Promise<void> {
  if (!name.value.trim() || busy.value) return
  busy.value = true
  try {
    const data = await createToken(name.value.trim())
    newToken.value = data.token
    showToken.value = true
    name.value = ''
    await load()
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    busy.value = false
  }
}

async function revoke(): Promise<void> {
  if (!revokeTarget.value || revoking.value) return
  revoking.value = true
  try {
    await deleteToken(revokeTarget.value.id)
    toast('ok', 'Токен отозван')
    revokeTarget.value = null
    await load()
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    revoking.value = false
  }
}

async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(newToken.value)
    toast('ok', 'Токен скопирован')
  } catch {
    toast('err', 'Браузер не разрешил копирование')
  }
}

onMounted(load)
</script>

<template>
  <div class="page-head">
    <div>
      <h1>API-токены</h1>
      <p class="muted">Bearer-токены для чтения списка ботов и статуса.</p>
    </div>
  </div>

  <section class="card">
    <h2>Новый токен</h2>
    <form class="inline-form" @submit.prevent="create">
      <input v-model.trim="name" maxlength="64" placeholder="monitoring" required />
      <button class="btn primary" type="submit" :disabled="busy">
        {{ busy ? 'Создаю…' : 'Создать' }}
      </button>
    </form>
  </section>

  <div v-if="loading" class="card skeleton tall" />
  <div v-else-if="tokens.length === 0" class="empty card">
    <Icon name="tokens" :size="26" />
    <h2>Токенов нет</h2>
    <p class="muted">Создайте токен для мониторинга или автоматизации.</p>
  </div>
  <div v-else class="card table-card">
    <table>
      <thead><tr><th>название</th><th>префикс</th><th>создан</th><th>последний раз</th><th></th></tr></thead>
      <tbody>
        <tr v-for="token in tokens" :key="token.id">
          <td>{{ token.name }}</td>
          <td class="mono">{{ token.prefix }}…</td>
          <td class="mono nowrap">{{ formatDate(token.created_at) }}</td>
          <td class="mono nowrap">{{ formatDate(token.last_used_at) }}</td>
          <td class="right">
            <button class="btn small danger" type="button" @click="revokeTarget = token">Отозвать</button>
          </td>
        </tr>
      </tbody>
    </table>
  </div>

  <Modal :open="showToken" title="Токен создан" @close="showToken = false">
    <p class="err">Скопируйте сейчас — больше он не отобразится.</p>
    <code class="token-value">{{ newToken }}</code>
    <template #footer>
      <button class="btn" type="button" @click="copy">Скопировать</button>
      <button class="btn primary" type="button" @click="showToken = false">Готово</button>
    </template>
  </Modal>

  <Modal :open="revokeTarget !== null" title="Отозвать токен" @close="revokeTarget = null">
    <p>Отозвать токен <strong>{{ revokeTarget?.name }}</strong>? Интеграции с ним перестанут работать.</p>
    <template #footer>
      <button class="btn" type="button" @click="revokeTarget = null">Отмена</button>
      <button class="btn danger" type="button" :disabled="revoking" @click="revoke">
        {{ revoking ? 'Отзываю…' : 'Отозвать' }}
      </button>
    </template>
  </Modal>
</template>
