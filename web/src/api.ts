export interface Bot {
  id: number
  name: string
  token_hint: string
  secret_hint: string
  webhook_domain: string
  webhook_path: string
  upstream_url: string
  enabled: boolean
  webhook_url: string
  updated_at: string
}

export interface BotInput {
  name: string
  token?: string
  webhook_secret?: string
  webhook_domain: string
  webhook_path: string
  upstream_url: string
  enabled: boolean
}

export interface TelegramInfo {
  ok: boolean
  ms?: number
  error?: string
}

export interface Overview {
  bots: Bot[]
  telegram: TelegramInfo
}

export interface TgUser {
  id: number
  is_bot: boolean
  first_name?: string
  username?: string
}

export interface TgHook {
  url: string
  has_custom_certificate: boolean
  pending_update_count: number
  last_error_date?: number
  last_error_message?: string
  ip_address?: string
  allowed_updates?: string[]
}

export interface BotStatus {
  probe: string
  probe_ok: boolean
  me: TgUser | null
  hook: TgHook | null
  error?: string
}

export interface EventItem {
  id: number
  time: string
  level: string
  bot_id: number
  kind: string
  message: string
}

export interface AuditItem {
  id: number
  time: string
  actor: string
  action: string
  details: string
}

export interface ApiToken {
  id: number
  name: string
  prefix: string
  created_at: string
  last_used_at?: string
}

export class ApiError extends Error {
  status: number

  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

let csrfToken = ''

export function setCSRF(token: string): void {
  csrfToken = token
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && csrfToken) headers['X-CSRF-Token'] = csrfToken

  let response: Response
  try {
    response = await fetch(`/api/panel${path}`, {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError('нет связи с сервером', 0)
  }

  const text = await response.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = { error: text }
    }
  }
  if (!response.ok) {
    const message =
      data && typeof data === 'object' && 'error' in data && typeof data.error === 'string'
        ? data.error
        : response.statusText || 'ошибка сервера'
    throw new ApiError(message, response.status)
  }
  return data as T
}

export async function login(loginName: string, password: string): Promise<{ user: string; csrf: string }> {
  const data = await request<{ ok: boolean; user: string; csrf: string }>('POST', '/login', {
    login: loginName,
    password,
  })
  return { user: data.user, csrf: data.csrf }
}

export async function logout(): Promise<void> {
  await request<{ ok: boolean }>('POST', '/logout')
}

export async function me(): Promise<{ user: string; csrf: string }> {
  const data = await request<{ ok: boolean; user: string; csrf: string }>('GET', '/me')
  return { user: data.user, csrf: data.csrf }
}

export async function overview(): Promise<Overview> {
  const data = await request<{ ok: boolean; bots: Bot[]; telegram: TelegramInfo }>('GET', '/overview')
  return { bots: data.bots ?? [], telegram: data.telegram }
}

export async function listBots(): Promise<Bot[]> {
  const data = await request<{ ok: boolean; bots: Bot[] }>('GET', '/bots')
  return data.bots ?? []
}

export async function getBot(id: number): Promise<Bot> {
  const data = await request<{ ok: boolean; bot: Bot }>('GET', `/bots/${id}`)
  return data.bot
}

export async function createBot(input: BotInput): Promise<Bot> {
  const data = await request<{ ok: boolean; bot: Bot }>('POST', '/bots', input)
  return data.bot
}

export async function updateBot(id: number, input: BotInput): Promise<Bot> {
  const data = await request<{ ok: boolean; bot: Bot }>('PUT', `/bots/${id}`, input)
  return data.bot
}

export async function deleteBot(id: number): Promise<void> {
  await request<{ ok: boolean }>('DELETE', `/bots/${id}`)
}

export async function toggleBot(id: number): Promise<Bot> {
  const data = await request<{ ok: boolean; bot: Bot }>('POST', `/bots/${id}/toggle`)
  return data.bot
}

export async function setWebhook(id: number, dropPending: boolean): Promise<void> {
  await request<{ ok: boolean }>('POST', `/bots/${id}/webhook`, { drop_pending: dropPending })
}

export async function deleteWebhook(id: number): Promise<void> {
  await request<{ ok: boolean }>('DELETE', `/bots/${id}/webhook`)
}

export async function botStatus(id: number): Promise<BotStatus> {
  return request<BotStatus>('GET', `/bots/${id}/status`)
}

export async function listEvents(limit = 200): Promise<EventItem[]> {
  const data = await request<{ ok: boolean; events: EventItem[] }>('GET', `/events?limit=${limit}`)
  return data.events ?? []
}

export async function listAudit(limit = 200): Promise<AuditItem[]> {
  const data = await request<{ ok: boolean; audit: AuditItem[] }>('GET', `/audit?limit=${limit}`)
  return data.audit ?? []
}

export async function listTokens(): Promise<ApiToken[]> {
  const data = await request<{ ok: boolean; tokens: ApiToken[] }>('GET', '/tokens')
  return data.tokens ?? []
}

export async function createToken(name: string): Promise<{ token: string; item: ApiToken }> {
  return request<{ ok: boolean; token: string; item: ApiToken }>('POST', '/tokens', { name })
}

export async function deleteToken(id: number): Promise<void> {
  await request<{ ok: boolean }>('DELETE', `/tokens/${id}`)
}
