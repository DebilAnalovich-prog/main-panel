export function errorText(error: unknown): string {
  if (error instanceof Error && error.message) return error.message
  return 'неизвестная ошибка'
}

export function formatDate(iso?: string): string {
  if (!iso) return '—'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString('ru-RU', {
    day: '2-digit',
    month: '2-digit',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function compactURL(value: string, max = 48): string {
  if (!value) return '—'
  if (value.length <= max) return value
  return `${value.slice(0, max - 1)}…`
}

export function levelClass(level: string): string {
  switch (level) {
    case 'error':
      return 'err'
    case 'warn':
      return 'warn'
    default:
      return 'ok'
  }
}
