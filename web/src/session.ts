import { reactive } from 'vue'
import * as api from './api'

export const session = reactive({
  user: '',
  csrf: '',
  ready: false,
  loading: false,
})

export async function ensureSession(): Promise<void> {
  if (session.ready || session.loading) return
  session.loading = true
  try {
    const data = await api.me()
    session.user = data.user
    session.csrf = data.csrf
    api.setCSRF(data.csrf)
  } catch {
    clear()
  } finally {
    session.ready = true
    session.loading = false
  }
}

export async function signIn(loginName: string, password: string): Promise<void> {
  const data = await api.login(loginName, password)
  session.user = data.user
  session.csrf = data.csrf
  session.ready = true
  api.setCSRF(data.csrf)
}

export async function signOut(): Promise<void> {
  try {
    await api.logout()
  } catch {
    // The cookie may already be gone; local state is cleared anyway.
  }
  clear()
  session.ready = true
}

function clear(): void {
  session.user = ''
  session.csrf = ''
  api.setCSRF('')
}
