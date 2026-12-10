<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { overview, toggleBot, type Bot, type TelegramInfo } from '../api'
import BotCard from '../components/BotCard.vue'
import Icon from '../components/Icon.vue'
import { errorText } from '../lib/format'
import { toast } from '../toast'

const bots = ref<Bot[]>([])
const telegram = ref<TelegramInfo>({ ok: false })
const loading = ref(true)

const enabled = computed(() => bots.value.filter((bot) => bot.enabled).length)

async function load(): Promise<void> {
  loading.value = true
  try {
    const data = await overview()
    bots.value = data.bots
    telegram.value = data.telegram
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    loading.value = false
  }
}

async function toggle(bot: Bot): Promise<void> {
  try {
    const updated = await toggleBot(bot.id)
    const index = bots.value.findIndex((item) => item.id === bot.id)
    if (index >= 0) bots.value[index] = updated
    toast('ok', updated.enabled ? 'Бот включён' : 'Бот выключен')
  } catch (err) {
    toast('err', errorText(err))
  }
}

onMounted(load)
</script>

<template>
  <div class="page-head">
    <div>
      <h1>Боты</h1>
      <p class="muted">Прозрачный релей: боты ходят на api.telegram.org и не знают о панели.</p>
    </div>
    <router-link to="/bots/new" class="btn primary">
      <Icon name="plus" :size="16" /> Добавить
    </router-link>
  </div>

  <div class="stats">
    <div class="stat">
      <span class="stat-label">всего</span>
      <strong>{{ bots.length }}</strong>
    </div>
    <div class="stat">
      <span class="stat-label">включено</span>
      <strong>{{ enabled }}</strong>
    </div>
    <div class="stat" :class="telegram.ok ? 'good' : 'bad'">
      <span class="stat-label">Telegram</span>
      <strong v-if="telegram.ok">{{ telegram.ms }} ms</strong>
      <strong v-else>нет связи</strong>
    </div>
  </div>

  <div v-if="loading" class="grid">
    <div v-for="n in 3" :key="n" class="bot-card skeleton" />
  </div>

  <div v-else-if="bots.length === 0" class="empty card">
    <Icon name="bots" :size="28" />
    <h2>Пока нет ботов</h2>
    <p class="muted">Добавьте первого бота: токен, домен вебхука и upstream.</p>
    <router-link to="/bots/new" class="btn primary">Добавить бота</router-link>
  </div>

  <div v-else class="grid">
    <BotCard v-for="bot in bots" :key="bot.id" :bot="bot" @toggle="toggle" />
  </div>

  <section class="card hint-card">
    <h2>Как подключить</h2>
    <ol class="muted">
      <li>Добавьте бота и укажите upstream — куда релей будет отдавать вебхуки.</li>
      <li>На сервере бота добавьте <code>IP релея api.telegram.org</code> в <code>/etc/hosts</code>.</li>
      <li>Нажмите «Установить вебхук» в карточке бота.</li>
      <li>Проверьте статус: <code>getMe</code> и <code>getWebhookInfo</code>.</li>
    </ol>
  </section>
</template>
