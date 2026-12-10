# Развёртывание

## 1. Требования

- Linux amd64/arm64, 1 vCPU, 512 МБ RAM, 1 ГБ диска достаточно; целевой сервер —
  1 vCPU / 2 ГБ / 20 ГБ.
- Go 1.26+ и Node 20+ только на машине сборки; на сервере нужен готовый бинарник.
- Порты **80** (ACME) и **443** (data plane).
- DNS: A-записи `panel.example.com` и `hook.example.com` → IP релея.
- Для `api.telegram.org` DNS не меняется: боты указывают на релей через
  `/etc/hosts`.

## 2. Установка

Соберите бинарник на машине разработчика:

```sh
make build          # npm ci + vite build + go build -> bin/main-panel
```

Дальше на сервере:

```sh
sudo useradd --system --home /var/lib/main-panel --shell /usr/sbin/nologin main-panel
sudo install -d -o main-panel -g main-panel -m 0750 /var/lib/main-panel /etc/main-panel
sudo install -m 0755 bin/main-panel /usr/local/bin/main-panel
sudo install -m 0644 deploy/main-panel.service /etc/systemd/system/main-panel.service
sudo install -m 0600 deploy/main-panel.env.example /etc/main-panel/main-panel.env
sudoedit /etc/main-panel/main-panel.env
```

Минимальный env:

```sh
MP_SECRET_KEY=<openssl rand -base64 32>
MP_ADMIN_PASSWORD=<пароль для первого запуска, потом удалить>
MP_ADMIN_HOST=panel.example.com
MP_DB=/var/lib/main-panel/main-panel.db
MP_ACME_EMAIL=you@example.com
MP_ALLOW_CIDRS=203.0.113.10/32
```

`MP_SECRET_KEY` и `MP_ADMIN_PASSWORD` не коммитить. После первого запуска
`MP_ADMIN_PASSWORD` можно удалить: хэш уже в БД.

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now main-panel
sudo systemctl status main-panel
journalctl -u main-panel -f
```

## 3. Firewall

```sh
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw allow from <ваш IP> to any port 22 proto tcp
sudo ufw enable
```

Панель на `127.0.0.1:8443` доступна только через SSH-туннель:

```sh
ssh -L 8443:127.0.0.1:8443 root@relay
# затем http://127.0.0.1:8443/
```

## 4. Проверка

```sh
curl -fsS https://panel.example.com/healthz
# {"ok":true,"version":"0.1.0"}

curl -fsS -o /dev/null -w '%{http_code}\n' https://panel.example.com/login
# 200
```

Панель: войдите как `admin`, добавьте бота.

Для вебхука:

1. Домен бота (`hook.example.com`) уже указывает на релей.
2. В карточке бота нажмите «Установить вебхук».
3. Проверьте `getWebhookInfo` на странице «Статус»: URL должен быть
   `https://hook.example.com/`, ошибок нет.
4. Отправьте боту сообщение — событие в панели, ответ в чате.

## 5. Сторона бота

На сервере бота (РФ):

```sh
echo "<IP релея> api.telegram.org" | sudo tee -a /etc/hosts
getent hosts api.telegram.org     # должен показать IP релея
curl -sS -o /dev/null -w '%{http_code}\n' https://api.telegram.org/
# любой HTTP-код от Telegram (200/302/401) означает, что passthrough работает
```

Важно: после правки `/etc/hosts` бот перестаёт ходить в Telegram напрямую.
Убедитесь, что IP сервера бота входит в `MP_ALLOW_CIDRS`, иначе соединения
будут отклоняться.

Боты и Mini App больше ничего не меняют: Mini App продолжает отдаваться
российским сервером, бот — работать как обычно.

## 6. Бэкап

```sh
# ежедневно
sqlite3 /var/lib/main-panel/main-panel.db ".backup '/var/backups/main-panel-$(date +%F).db'"
```

Копируйте БД и `MP_SECRET_KEY` **раздельно**: без ключа токены в бэкапе
бесполезны, но и не восстановить их без ключа.

## 7. Обновление

```sh
sudo install -m 0755 bin/main-panel /usr/local/bin/main-panel
sudo systemctl restart main-panel
curl -fsS https://panel.example.com/healthz
```

Схема создаётся идемпотентно; откат — вернуть предыдущий бинарник и
перезапустить. Формат БД обратно совместим в пределах v0.1.

## 8. Сброс пароля

```sh
sudo systemctl stop main-panel
sudo -u main-panel sqlite3 /var/lib/main-panel/main-panel.db "DELETE FROM admins; DELETE FROM sessions;"
sudo sed -i 's/^MP_ADMIN_PASSWORD=.*/MP_ADMIN_PASSWORD=новый-пароль/' /etc/main-panel/main-panel.env
sudo systemctl start main-panel
```

При старте создастся `admin` с новым паролем; после входа удалите
`MP_ADMIN_PASSWORD` из env.

## 9. Мониторинг

- `GET /healthz` на домене панели — 200 и `{"ok":true}`.
- `journalctl -u main-panel` — ошибки dial/upstream.
- Панель → «События»: `passthrough denied`, `upstream error`.
- Внешний чек: `curl -fsS https://hook.example.com/ -X POST` вернёт 404/405,
  но не таймаут.

## 10. Откат и аварии

| Симптом | Действие |
|---|---|
| Бот не видит Telegram | Проверить `/etc/hosts` на боте, `MP_ALLOW_CIDRS`, `journalctl` |
| Вебхук 502 | Поднять upstream бота, проверить URL и сертификат |
| Нет сертификата | Проверить DNS, порт 80, `journalctl` (ACME), лимиты LE |
| Панель не открывается | Проверить `MP_ADMIN_HOST`, DNS, 443; локально — SSH-туннель |
| Подозрение на абьюз | Сузить `MP_ALLOW_CIDRS`, остановить сервис |
