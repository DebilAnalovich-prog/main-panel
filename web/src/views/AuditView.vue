<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { listAudit, type AuditItem } from '../api'
import Icon from '../components/Icon.vue'
import { errorText, formatDate } from '../lib/format'
import { toast } from '../toast'

const rows = ref<AuditItem[]>([])
const loading = ref(true)

async function load(): Promise<void> {
  loading.value = true
  try {
    rows.value = await listAudit(300)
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
      <h1>Аудит</h1>
      <p class="muted">Кто и что менял в панели.</p>
    </div>
    <button class="btn" type="button" :disabled="loading" @click="load">
      <Icon name="refresh" :size="16" /> Обновить
    </button>
  </div>

  <div v-if="loading" class="card skeleton tall" />
  <div v-else-if="rows.length === 0" class="empty card">
    <Icon name="audit" :size="26" />
    <h2>Записей нет</h2>
    <p class="muted">Действия появятся после первых изменений.</p>
  </div>
  <div v-else class="card table-card">
    <table>
      <thead><tr><th>время</th><th>кто</th><th>действие</th><th>детали</th></tr></thead>
      <tbody>
        <tr v-for="row in rows" :key="row.id">
          <td class="mono nowrap">{{ formatDate(row.time) }}</td>
          <td>{{ row.actor }}</td>
          <td class="mono">{{ row.action }}</td>
          <td class="mono">{{ row.details }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
