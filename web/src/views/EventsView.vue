<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { listEvents, type EventItem } from '../api'
import Icon from '../components/Icon.vue'
import { errorText, formatDate, levelClass } from '../lib/format'
import { toast } from '../toast'

const events = ref<EventItem[]>([])
const loading = ref(true)
const filter = ref('all')
const levels = ['all', 'error', 'warn', 'info'] as const

const filtered = computed(() => {
  if (filter.value === 'all') return events.value
  return events.value.filter((item) => item.level === filter.value)
})

const counts = computed(() => ({
  error: events.value.filter((item) => item.level === 'error').length,
  warn: events.value.filter((item) => item.level === 'warn').length,
}))

async function load(): Promise<void> {
  loading.value = true
  try {
    events.value = await listEvents(300)
  } catch (err) {
    toast('err', errorText(err))
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="page-head">
    <div>
      <h1>События</h1>
      <p class="muted">Метаданные без тел сообщений: {{ counts.error }} ошибок, {{ counts.warn }} предупреждений.</p>
    </div>
    <button class="btn" type="button" :disabled="loading" @click="load">
      <Icon name="refresh" :size="16" /> Обновить
    </button>
  </div>

  <div class="filters">
    <button
      v-for="level in levels"
      :key="level"
      class="chip-btn"
      :class="{ on: filter === level }"
      type="button"
      @click="filter = level"
    >
      {{ level === 'all' ? 'все' : level }}
    </button>
  </div>

  <div v-if="loading" class="card skeleton tall" />
  <div v-else-if="filtered.length === 0" class="empty card">
    <Icon name="events" :size="26" />
    <h2>Событий нет</h2>
    <p class="muted">Пока всё спокойно.</p>
  </div>
  <div v-else class="card table-card">
    <table>
      <thead>
        <tr><th>время</th><th>уровень</th><th>бот</th><th>тип</th><th>сообщение</th></tr>
      </thead>
      <tbody>
        <tr v-for="item in filtered" :key="item.id">
          <td class="mono nowrap">{{ formatDate(item.time) }}</td>
          <td><span class="level" :class="levelClass(item.level)">{{ item.level }}</span></td>
          <td>{{ item.bot_id || '—' }}</td>
          <td class="mono">{{ item.kind }}</td>
          <td class="mono">{{ item.message }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
