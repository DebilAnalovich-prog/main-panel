# main-panel

Прозрачный релей Telegram Bot API с небольшой панелью управления.

Бот в России указывает `api.telegram.org` на этот сервер, релей передаёт TLS
насквозь до Telegram, и бот **не знает**, что перед ним не Telegram: он видит
настоящий сертификат, тот же протокол и те же ответы. Вебхуки приходят на домен
бота и уходят в его upstream. Панель хранит только маршруты, токены (в
шифрованном виде) и статусы — сообщения пользователей не сохраняются.

```
Telegram ──TLS──► relay:443 ──passthrough──► api.telegram.org
Telegram ──POST──► hook.example.com ──forward──► https://bot.internal/
```

## Зачем

- Mini App и бот живут в РФ, а к Telegram ходит только релей за границей.
- Релей не терминирует TLS для `api.telegram.org`: трафик бота остаётся
  end-to-end шифрованным, токен и сообщения релею недоступны.
- Нет VPN-протокола: снаружи это обычный HTTPS к вашим доменам.
- Один бинарник, SQLite и встроенный SPA; на сервере не нужен Node.

## Сборка

Нужен Go 1.26+ и Node 20+ — Node только на машине сборки.

```sh
make build          # npm ci + vite build, затем go build -> bin/main-panel
make test           # go test ./...
make web-test       # vitest
make vet
```

Фронтенд живёт в `web/` (Vue 3 + Vite + TypeScript), собирается в `web/dist` и
встраивается в бинарник через `go:embed`. На сервере Node не нужен.

Разработка фронтенда:

```sh
# терминал 1: бэкенд на loopback
MP_ADMIN_LISTEN=127.0.0.1:18090 MP_LISTEN=127.0.0.1:18443 \
MP_HTTP_LISTEN=off MP_DB=/tmp/mp.db MP_SECRET_KEY=... \
MP_ADMIN_PASSWORD=... go run .

# терминал 2: Vite с прокси /api -> :18090
cd web && npm run dev
# http://localhost:5173
```

## Быстрый старт (локально)

```sh
export MP_SECRET_KEY="$(openssl rand -base64 32)"
export MP_ADMIN_PASSWORD='correct horse battery'
export MP_DB=/tmp/main-panel.db
export MP_LISTEN=127.0.0.1:18443
export MP_HTTP_LISTEN=off
export MP_ADMIN_HOST=panel.local
export MP_ADMIN_LISTEN=127.0.0.1:18090
# Для локального HTTPS нужен сертификат с SAN panel.local:
export MP_TLS_CERT=/tmp/cert.pem MP_TLS_KEY=/tmp/key.pem
make web && go run .
```

Панель: `http://127.0.0.1:18090/` (или `https://panel.local:18443/`).
Первый вход: `admin` и пароль из `MP_ADMIN_PASSWORD`.

## Панель

Отдельный SPA на Vue 3, собранный в статику и встроенный в бинарник. Страницы:

- **Боты** — карточки со статусом, доменом, upstream и маской токена.
- **Бот** — создание и редактирование, установка и снятие вебхука, вкл/выкл, удаление.
- **Статус** — `getMe`, `getWebhookInfo`, проверка доступности Telegram.
- **События** и **Аудит** — метаданные без тел сообщений.
- **API** — Bearer-токены для автоматизации.

Фронтенд не использует UI-библиотек и CDN: ~44 КБ gzip JS, один CSS, CSP без
inline-скриптов. Авторизация — cookie-сессия, CSRF-заголовок `X-CSRF-Token`.

## Переменные окружения

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `MP_LISTEN` | `:443` | Data plane: passthrough и вебхуки |
| `MP_HTTP_LISTEN` | `:80` | ACME HTTP-01 и редирект; `off` отключает |
| `MP_ADMIN_LISTEN` | `127.0.0.1:8443` | Панель по loopback без TLS (для SSH-туннеля); пусто — выключить |
| `MP_ADMIN_HOST` | — | Публичный домен панели (TLS через ACME) |
| `MP_TELEGRAM_HOST` | `api.telegram.org` | Хост, который проксируется насквозь |
| `MP_TELEGRAM_IPS` | — | Прибитые IP Telegram через запятую; иначе DNS |
| `MP_ALLOW_CIDRS` | — | Кто может пользоваться passthrough; пусто — **никто** |
| `MP_DB` | `data/main-panel.db` | SQLite |
| `MP_SECRET_KEY` | — | base64 32 байта, шифрует токены |
| `MP_ADMIN_PASSWORD` | — | Только для создания первого админа |
| `MP_ACME_EMAIL` | — | Контакт Let's Encrypt |
| `MP_ACME_STAGING` | `false` | Тестовый CA |
| `MP_ACME_CACHE` | `data/acme` | Кэш сертификатов |
| `MP_TLS_CERT` / `MP_TLS_KEY` | — | Статический сертификат вместо ACME |
| `MP_UPSTREAM_TIMEOUT` | `25s` | Таймаут форварда вебхука |
| `MP_MAX_WEBHOOK_BODY` | `1 MiB` | Лимит тела апдейта |
| `MP_SESSION_TTL` | `12h` | Время жизни сессии |
| `MP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Как подключить бота

1. В панели добавьте бота: токен, секрет вебхука (можно сгенерировать),
   домен вебхука, upstream URL бота.
2. На сервере бота добавьте в `/etc/hosts`:
   ```
   <IP релея> api.telegram.org
   ```
   Бот продолжает ходить на `https://api.telegram.org`, TLS проверяется по
   настоящему сертификату Telegram.
3. В панели нажмите «Установить вебхук». Telegram будет присылать апдейты на
   `https://<домен>/<путь>`, релей перешлёт их в upstream.
4. Убедитесь, что IP сервера бота входит в `MP_ALLOW_CIDRS`, иначе passthrough
   закрыт.

Вебхук-домен должен резолвиться в релей (A/AAAA), порт 80 открыт для ACME.
Панель и вебхуки используют сертификаты Let's Encrypt; `api.telegram.org`
сертификат не нужен — там passthrough.

## Безопасность

- Токены и секреты вебхуков шифруются AES-256-GCM ключом `MP_SECRET_KEY`.
- Пароль администратора — bcrypt, сессии серверные, CSRF на всех POST.
- CSP без inline, HSTS, `X-Frame-Options: DENY`, `nosniff`.
- Passthrough закрыт allowlist-ом и rate limit-ом; по умолчанию запрещён.
- Вебхуки: только `https`, без редиректов, таймаут, лимит тела.
- Тела сообщений и токены не попадают в логи и события.

Подробнее — [docs/SECURITY.md](docs/SECURITY.md).

## Ограничения v0.1

- Один администратор, смена пароля — через сброс (см. DEPLOY.md).
- ACME только HTTP-01.
- Нет метрик Prometheus (только `/healthz` и API).
- Один `MP_TELEGRAM_HOST`.

## Документация

- [docs/ANALYSIS.md](docs/ANALYSIS.md) — разбор 17 панелей и рамки проекта.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — как устроен data plane.
- [docs/SECURITY.md](docs/SECURITY.md) — модель угроз и чек-лист.
- [docs/DEPLOY.md](docs/DEPLOY.md) — установка, systemd, проверки, откат.

## Лицензия

MIT. См. [LICENSE](LICENSE).
