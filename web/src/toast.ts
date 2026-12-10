import { reactive } from 'vue'

export interface ToastItem {
  id: number
  kind: 'ok' | 'err'
  text: string
}

export const toasts = reactive<ToastItem[]>([])

let seq = 0

export function toast(kind: 'ok' | 'err', text: string, ttl = 4000): void {
  const id = ++seq
  toasts.push({ id, kind, text })
  window.setTimeout(() => dismiss(id), ttl)
}

export function dismiss(id: number): void {
  const index = toasts.findIndex((item) => item.id === id)
  if (index >= 0) toasts.splice(index, 1)
}
