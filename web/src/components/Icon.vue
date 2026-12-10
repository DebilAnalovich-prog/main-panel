<script setup lang="ts">
const props = withDefaults(defineProps<{ name: string; size?: number }>(), { size: 18 })

const paths: Record<string, string> = {
  bots: 'M4 5h16v14H4z|M8 9h.01|M16 9h.01|M9 14h6',
  events: 'M3 12h4l2-7 4 14 2-7h6',
  activity: 'M3 12h4l2-7 4 14 2-7h6',
  audit: 'M12 3l8 4v5c0 5-3.5 8-8 9-4.5-1-8-4-8-9V7z|M9 12l2 2 4-4',
  tokens: 'M14 7a4 4 0 1 1-3.5 6H8v3H5v-3H3v-3h7.5A4 4 0 0 1 14 7z',
  plus: 'M12 5v14|M5 12h14',
  refresh: 'M20 12a8 8 0 1 1-2.3-5.7|M20 4v4h-4',
  trash: 'M4 7h16|M9 7V4h6v3|M6 7l1 13h10l1-13',
  power: 'M12 3v9|M6.6 6.6a8 8 0 1 0 10.8 0',
  link: 'M10 13a5 5 0 0 0 7 0l2-2a5 5 0 0 0-7-7l-1 1|M14 11a5 5 0 0 0-7 0l-2 2a5 5 0 0 0 7 7l1-1',
  back: 'M19 12H5|M12 19l-7-7 7-7',
  copy: 'M9 9h10v10H9z|M5 15V5h10',
  check: 'M5 12l4 4L19 6',
  x: 'M6 6l12 12|M18 6L6 18',
  external: 'M14 4h6v6|M20 4l-9 9|M10 5H5v14h14v-5',
  key: 'M14 7a4 4 0 1 1-3.5 6H8v3H5v-3H3v-3h7.5A4 4 0 0 1 14 7z',
  webhook: 'M8 12a4 4 0 1 1 8 0|M12 12l4 7|M12 12l-4 7|M6 19h12',
  clock: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z|M12 7v5l3 2',
}

const raw = paths[props.name] ?? ''
const segments = raw.split('|').filter(Boolean)
</script>

<template>
  <svg
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.8"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path v-for="(d, i) in segments" :key="i" :d="d" />
  </svg>
</template>
