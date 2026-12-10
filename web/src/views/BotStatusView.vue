<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { botStatus, type BotStatus } from '../api'
import Icon from '../components/Icon.vue'
import { errorText, formatDate } from '../lib/format'
import { toast } from '../toast'

const route = useRoute()
const id = computed(() => Number(route.params.id) || 0)
const status = ref<BotStatus | null>(null)
const loading = ref(true)
const failed = ref('')

async function load(): Promise<void> {
  loading.value = true
  failed.value = ''
  try {
    status.value = await botStatus(id.value)
  } catch (err) {
    failed.value = errorText(err)
    toast('err', failed.value)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="page-head">
    <div>
      <router-link :to="`/bots/${id}`" class="back"><Icon name="back" :size="15" /> К боту</router-link>
      <h1>Статус</h1>
      <p class="muted">Живая проверка Telegram и вебхука бота.</p>
    </div>
    <div class="head-actions">
      <button class="btn" type="button" :disabled="loading" @click="load">
        <Icon name="refresh" :size="16" /> Обновить
      </button>
    </div>
  </div>

  <div v-if="loading" class="card skeleton tall" />

  <template v-else>
    <p v-if="failed" class="card error-card">{{ failed }}</p>

    <section v-if="status" class="card" :class="status.probe_ok ? 'good-card' : 'bad-card'">
      <h2>Telegram</h2>
      <p class="mono">{{ status.probe }}</p>
    </section>

    <section v-if="status?.me" class="card">
      <h2>getMe</h2>
      <dl class="kv">
        <div><dt>username</dt><dd class="mono">@{{ status.me.username || '—' }}</dd></div>
        <div><dt>id</dt><dd class="mono">{{ status.me.id }}</dd></div>
        <div><dt>бот</dt><dd>{{ status.me.is_bot ? 'да' : 'нет' }}</dd></div>
        <div><dt>имя</dt><dd>{{ status.me.first_name || '—' }}</dd></div>
      </dl>
    </section>

    <section v-if="status?.hook" class="card">
      <h2>getWebhookInfo</h2>
      <dl class="kv">
        <div>
          <dt>URL</dt>
          <dd class="mono">{{ status.hook.url || 'не установлен' }}</dd>
        </div>
        <div><dt>ожидают</dt><dd>{{ status.hook.pending_update_count }}</dd></div>
        <div><dt>свой сертификат</dt><dd>{{ status.hook.has_custom_certificate ? 'да' : 'нет' }}</dd></div>
        <div><dt>IP</dt><dd class="mono">{{ status.hook.ip_address || '—' }}</dd></div>
        <div v-if="status.hook.last_error_date">
          <dt>последняя ошибка</dt>
          <dd class="err">{{ formatDate(new Date(status.hook.last_error_date * 1000).toISOString()) }}</dd>
        </div>
      </dl>
      <p v-if="status.hook.last_error_message" class="form-error">{{ status.hook.last_error_message }}</p>
    </section>

    <p v-if="status?.error" class="card error-card">{{ status.error }}</p>
  </template>
</template>
