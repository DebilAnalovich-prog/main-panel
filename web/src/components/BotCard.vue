<script setup lang="ts">
import type { Bot } from '../api'
import Icon from './Icon.vue'

defineProps<{ bot: Bot }>()
const emit = defineEmits<{ (e: 'toggle', bot: Bot): void }>()
</script>

<template>
  <article class="bot-card" :class="{ off: !bot.enabled }">
    <header class="bot-head">
      <div class="bot-title">
        <span class="dot" :class="bot.enabled ? 'live' : 'dead'" aria-hidden="true" />
        <router-link :to="`/bots/${bot.id}`" class="bot-name">{{ bot.name }}</router-link>
      </div>
      <span class="chip" :class="bot.enabled ? 'ok' : 'muted'">{{ bot.enabled ? 'включён' : 'выключен' }}</span>
    </header>

    <dl class="bot-meta">
      <div>
        <dt>вебхук</dt>
        <dd class="mono">{{ bot.webhook_domain ? `${bot.webhook_domain}${bot.webhook_path}` : 'не настроен' }}</dd>
      </div>
      <div>
        <dt>upstream</dt>
        <dd class="mono">{{ bot.upstream_url || 'не задан' }}</dd>
      </div>
      <div>
        <dt>токен</dt>
        <dd class="mono">{{ bot.token_hint || '—' }}</dd>
      </div>
    </dl>

    <footer class="bot-actions">
      <router-link :to="`/bots/${bot.id}`" class="btn subtle">Открыть</router-link>
      <router-link :to="`/bots/${bot.id}/status`" class="btn subtle">
        <Icon name="activity" :size="15" /> Статус
      </router-link>
      <button class="btn subtle" type="button" @click="emit('toggle', bot)">
        <Icon name="power" :size="15" /> {{ bot.enabled ? 'Выключить' : 'Включить' }}
      </button>
    </footer>
  </article>
</template>
