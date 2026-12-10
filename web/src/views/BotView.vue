<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  createBot,
  deleteBot,
  deleteWebhook,
  getBot,
  setWebhook,
  toggleBot,
  updateBot,
  type Bot,
} from '../api'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import { errorText } from '../lib/format'
import { toast } from '../toast'

const route = useRoute()
const router = useRouter()

const id = computed(() => Number(route.params.id) || 0)
const editing = computed(() => id.value > 0)
const loading = ref(editing.value)
const saving = ref(false)
const bot = ref<Bot | null>(null)

const form = reactive({
  name: '',
  token: '',
  webhook_secret: '',
  webhook_domain: '',
  webhook_path: '/',
  upstream_url: '',
  enabled: true,
})

const showDelete = ref(false)
const showHook = ref(false)
const dropPending = ref(false)
const deleting = ref(false)

async function load(): Promise<void> {
  if (!editing.value) return
  loading.value = true
  try {
    const data = await getBot(id.value)
    bot.value = data
    form.name = data.name
    form.webhook_domain = data.webhook_domain
    form.webhook_path = data.webhook_path || '/'
    form.upstream_url = data.upstream_url
    form.enabled = data.enabled
  } catch (err) {
    toast('err', errorText(err))
    await router.replace('/')
  } finally {
    loading.value = false
  }
}

async function save(): Promise<void> {
  if (saving.value) return
  if (!form.name.trim()) {
    toast('err', 'имя обязательно')
    return
  }
  if (!editing.value && !form.token.trim()) {
    toast('err', 'токен обязателен')
    return
  }
  saving.value = true
  try {
    const payload = {
      name: form.name.trim(),
      token: form.token.trim() || undefined,
      webhook_secret: form.webhook_secret.trim() || undefined,
      webhook_domain: form.webhook_domain.trim(),
      webhook_path: form.webhook_path.trim() || '/',
      upstream_url: form.upstream_url.trim(),
      enabled: form.enabled,
    }
    if (editing.value) {
      const updated = await updateBot(id.value, payload)
      bot.value = updated
      form.token = ''
      form.webhook_secret = ''
      toast('ok', 'Бот сохранён')
    } else {
      const created = await createBot(payload)
      toast('ok', 'Бот создан')
      await router.replace(`/bots/${created.id}`)
    }
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    saving.value = false
  }
}

async function doToggle(): Promise<void> {
  if (!bot.value) return
  try {
    const updated = await toggleBot(bot.value.id)
    bot.value = updated
    form.enabled = updated.enabled
    toast('ok', updated.enabled ? 'Бот включён' : 'Бот выключен')
  } catch (err) {
    toast('err', errorText(err))
  }
}

async function applyWebhook(): Promise<void> {
  if (!bot.value) return
  try {
    await setWebhook(bot.value.id, dropPending.value)
    showHook.value = false
    dropPending.value = false
    toast('ok', 'Вебхук установлен')
  } catch (err) {
    toast('err', errorText(err))
  }
}

async function removeWebhook(): Promise<void> {
  if (!bot.value) return
  try {
    await deleteWebhook(bot.value.id)
    toast('ok', 'Вебхук снят')
  } catch (err) {
    toast('err', errorText(err))
  }
}

async function remove(): Promise<void> {
  if (!bot.value || deleting.value) return
  deleting.value = true
  try {
    await deleteBot(bot.value.id)
    toast('ok', 'Бот удалён')
    await router.replace('/')
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    deleting.value = false
    showDelete.value = false
  }
}

async function copyWebhook(): Promise<void> {
  if (!bot.value?.webhook_url) return
  try {
    await navigator.clipboard.writeText(bot.value.webhook_url)
    toast('ok', 'Адрес скопирован')
  } catch {
    toast('err', 'Браузер не разрешил копирование')
  }
}

onMounted(load)
</script>

<template>
  <div class="page-head">
    <div>
      <router-link to="/" class="back"><Icon name="back" :size="15" /> К ботам</router-link>
      <h1>{{ editing ? (bot?.name || 'Бот') : 'Новый бот' }}</h1>
      <p class="muted">{{ editing ? `id ${id}` : 'Заполните токен, домен вебхука и upstream' }}</p>
    </div>
    <div class="head-actions">
      <router-link v-if="editing" :to="`/bots/${id}/status`" class="btn">
        <Icon name="activity" :size="16" /> Статус
      </router-link>
      <button class="btn primary" type="button" :disabled="saving || loading" @click="save">
        {{ saving ? 'Сохраняю…' : 'Сохранить' }}
      </button>
    </div>
  </div>

  <div v-if="loading" class="card skeleton tall" />

  <div v-else class="bot-layout">
    <form class="stack" @submit.prevent="save">
      <section class="card">
        <h2>Бот</h2>
        <label class="field">
          <span>Имя</span>
          <input v-model.trim="form.name" maxlength="64" required placeholder="Тихая библиотека · Поддержка" />
        </label>

        <label class="field">
          <span>Токен</span>
          <input
            v-model="form.token"
            type="password"
            autocomplete="new-password"
            :placeholder="bot?.token_hint || '123456789:AA…'"
          />
          <small class="hint">{{ editing ? 'оставьте пустым, чтобы не менять' : 'обязателен, хранится зашифрованным' }}</small>
        </label>

        <label class="check">
          <input v-model="form.enabled" type="checkbox" />
          <span>Бот включён</span>
        </label>
      </section>

      <section class="card">
        <h2>Вебхук</h2>
        <div class="grid2">
          <label class="field">
            <span>Домен</span>
            <input v-model.trim="form.webhook_domain" placeholder="hook.example.com" />
          </label>
          <label class="field">
            <span>Путь</span>
            <input v-model.trim="form.webhook_path" placeholder="/" />
          </label>
        </div>

        <label class="field">
          <span>Секрет вебхука</span>
          <input
            v-model="form.webhook_secret"
            type="password"
            autocomplete="new-password"
            :placeholder="bot?.secret_hint || 'сгенерируется автоматически'"
          />
          <small class="hint">Telegram присылает его в X-Telegram-Bot-Api-Secret-Token</small>
        </label>

        <label class="field">
          <span>Upstream URL</span>
          <input v-model.trim="form.upstream_url" placeholder="https://bot.example.com/" />
          <small class="hint">куда релей пересылает POST; только https</small>
        </label>

        <div v-if="bot?.webhook_url" class="copy-row">
          <code class="mono">{{ bot.webhook_url }}</code>
          <button class="icon-btn" type="button" title="Скопировать" @click="copyWebhook">
            <Icon name="copy" :size="16" />
          </button>
        </div>
      </section>
    </form>

    <aside class="stack">
      <section v-if="editing" class="card">
        <h2>Действия</h2>
        <div class="stack-sm">
          <button class="btn subtle" type="button" @click="showHook = true">
            <Icon name="webhook" :size="16" /> Установить вебхук
          </button>
          <button class="btn subtle" type="button" @click="removeWebhook">
            <Icon name="x" :size="16" /> Снять вебхук
          </button>
          <button class="btn subtle" type="button" @click="doToggle">
            <Icon name="power" :size="16" /> {{ form.enabled ? 'Выключить' : 'Включить' }}
          </button>
          <router-link :to="`/bots/${id}/status`" class="btn subtle">
            <Icon name="activity" :size="16" /> Проверить статус
          </router-link>
        </div>
      </section>

      <section v-if="editing" class="card danger-zone">
        <h2>Удаление</h2>
        <p class="muted">Бот исчезнет из релея. Токен и настройки будут потеряны.</p>
        <button class="btn danger" type="button" @click="showDelete = true">
          <Icon name="trash" :size="16" /> Удалить бота
        </button>
      </section>

      <section class="card">
        <h2>Прозрачность</h2>
        <p class="muted">
          Бот ходит на <code>api.telegram.org</code>. Если в <code>/etc/hosts</code> указан IP релея,
          TLS проходит насквозь, и бот видит настоящий сертификат Telegram.
        </p>
      </section>
    </aside>
  </div>

  <Modal :open="showHook" title="Установить вебхук" @close="showHook = false">
    <p class="muted">
      Telegram начнёт присылать апдейты на <code>{{ bot?.webhook_url || 'адрес бота' }}</code>.
    </p>
    <label class="check">
      <input v-model="dropPending" type="checkbox" />
      <span>Сбросить накопившиеся апдейты</span>
    </label>
    <template #footer>
      <button class="btn" type="button" @click="showHook = false">Отмена</button>
      <button class="btn primary" type="button" @click="applyWebhook">Установить</button>
    </template>
  </Modal>

  <Modal :open="showDelete" title="Удалить бота" @close="showDelete = false">
    <p>Удалить <strong>{{ bot?.name }}</strong>? Действие необратимо.</p>
    <template #footer>
      <button class="btn" type="button" @click="showDelete = false">Отмена</button>
      <button class="btn danger" type="button" :disabled="deleting" @click="remove">
        {{ deleting ? 'Удаляю…' : 'Удалить' }}
      </button>
    </template>
  </Modal>
</template>
