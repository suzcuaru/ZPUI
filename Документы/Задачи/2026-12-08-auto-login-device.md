---
статус: выполнена
дата: 2026-12-08
---

# Автоматический вход в аккаунт на уже авторизованном устройстве

## Проблема

Пользователь один раз вошёл в аккаунт на устройстве, сервер это устройство знает
(`devices`, `device_accounts`), но после потери/истечения сессии приложение снова
показывает форму входа с паролем и кодом аутентификатора.

Автоматический вход «по одному факту, что `dev.ID` известен серверу» делать
**нельзя**: `dev.ID` и MAC не секреты (уходят в каждом запросе, MAC подделывается),
`hw_fp` в `control/api` используется только для аналитики
(`control/api/syncproto.go:306-316`). Такой «автологин» был бы обходом
аутентификации: зная чужой `device_id`, любой получил бы сессию жертвы.

Нужен секрет устройства, выданный сервером после нормального входа, и обмен этого
секрета на обычную сессию.

## Цель

Если устройство уже авторизовалось и привязано к аккаунту, приложение при старте
само входит в аккаунт без ввода пароля; явный выход «забывает» устройство.

## Требования

### Сервер (ZPUI-Server/control/api)

- **S1.** Новая таблица `device_tokens` (token_hash PK, device_id, account_id,
  created_at, last_used_at, expires_at, revoked) + индекс по device_id.
  Секрет хранится только хешем (sha256), не в открытом виде.
- **S2.** После успешного входа/регистрации/подтверждения сайт-кода, если
  известен `device_id`, сервер выдаёт (или ротирует) device-token и возвращает
  его в ответе рядом с `session`/`account`: `device_token`,
  `device_token_expires_at`.
- **S3.** Новый op `auth.device` в `/api/sync`: payload `{device_token}`,
  паспорт `dev` в конверте. Проверки: хеш найден, `device_id` совпадает с
  `env.Dev.ID`, не отозван, не просрочен, аккаунт не забанен, связка
  `device_accounts` существует, лимит устройств. Успех — `createSession` +
  `authPayload` (и ротация токена). Ошибки: `auth_required`, `account_banned`,
  `device_limit`, `rate_limited`.
- **S4.** Device-token отзывается при явном выходе, отвязке устройства, сбросе
  пароля и удалении аккаунта.
- **S5.** Старые клиенты/серверы совместимы: неизвестный op отвечает
  `unknown_op`, отсутствие device_token в ответе ничего не ломает.

### Клиент (ZPUI)

- **C1.** Device-token хранится в `ServerConfig` (`config.json`) рядом с
  `AccountToken` и переживает обновление приложения; переустановка его теряет
  (как и сессию).
- **C2.** При успешном входе/регистрации/подтверждении (`saveSession`)
  device-token из ответа сохраняется.
- **C3.** Новый биндинг `V4DeviceLogin`: `auth.device` → `parseSessionBlock` →
  `saveSession` → `sessionMap`. `auth_required`/`unknown_op` → стереть токен,
  вернуть `not_authorized` (фронт показывает форму).
- **C4.** На старте, если `AccountToken == ""` и device-token есть, приложение
  вызывает `V4DeviceLogin` один раз; успех обновляет состояние аккаунта, неудача
  молча возвращает форму входа (с бэкоффом, без шторма повторов).
- **C5.** Явный выход (`V4Logout`) удаляет device-token: «Выйти» и есть
  «забыть устройство». Отдельного тумблера нет.

## Не-цели

- Не входить по `dev.ID`/MAC без секрета устройства.
- Не менять формат существующих ответов `auth.login`/`session`.
- Не хранить секрет устройства в открытом виде на сервере или в логах.

## Критерии приёмки

- **A1.** Сервер: после входа в ответе есть `device_token`; повторный
  `auth.device` с ним и тем же `dev.ID` выдаёт сессию.
- **A2.** Сервер: `auth.device` с чужим `dev.ID`, отозванным или просроченным
  токеном → `auth_required`, сессии нет.
- **A3.** Сервер: после `UnbindDevice`/сброса пароля device-token не действует.
- **A4.** Клиент: при пустом `AccountToken` и сохранённом device-token старт
  входит в аккаунт; при `auth_required` токен стирается и показывается форма.
- **A5.** Клиент: `V4Logout` стирает device-token; повторного автологина нет.
- **A6.** `go vet ./...`, `go test ./...` обоих репозиториев, `npm run build`
  зелёные.

## План

| Область | Файлы |
|---|---|
| Сервер: схема/сессии | `ZPUI-Server/control/api/store.go`, `sessions.go`, новый `device_tokens.go` |
| Сервер: выдача и op | `control/api/auth_email.go`, `auth_codes.go`, `syncauth.go`, `devices.go` |
| Клиент: хранение | `internal/config/config.go` |
| Клиент: вход | `internal/app/app_auth_sync.go`, `app_sync.go`, `app_startup.go` |
| Клиент: UI | `web/src/App.jsx`, `web/src/components/account/AuthForm.jsx` (только если нужно) |

## Итог

Реализовано 08.12 в двух репозиториях: серверная и клиентская части.

**Сервер (`ZPUI-Server/control/api`):**
- `store.go` — таблица `device_tokens` (`token_hash` PK, `device_id`, `account_id`,
  `created_at`, `last_used_at`, `expires_at`, `revoked`) + индекс по `device_id`.
- `device_tokens.go` (новый) — выпуск/ротация секрета (`issueDeviceToken`), проверка с
  обязательной привязкой к `device_id` (`deviceTokenAccount`), отзыв (`revokeDeviceTokens`),
  `authPayloadDevice` (authPayload + `device_token`/`device_token_expires_at`).
- `auth_email.go`, `auth_codes.go` — секрет выдаётся после входа, email-2FA, регистрации,
  подтверждения сайт-кода и claim; отзывается при выходе, отвязке (`devices.go`), сбросе пароля
  и удалении аккаунта; `sessions.go` чистит просроченные.
- `syncauth.go` — op `auth.device`: per-IP лимит, проверка секрета вместе с паспортом конверта,
  связки `device_accounts`, бана; выдаёт обычную сессию и ротирует секрет.
- Тесты: `device_tokens_test.go` (`TestHashDeviceToken`), каталог ops обновлён.
- Проверки: `go build ./...`, `go vet ./...`, `go test ./...` в `control/api` зелёные
  (интеграционные тесты БД без `TEST_DATABASE_URL` пропускаются — Postgres здесь недоступен).

**Клиент (`ZPUI`):**
- `internal/config/config.go` — `ServerConfig.DeviceToken`, `GetDeviceSecret`/`SetDeviceSecret`.
- `internal/app/app_auth_sync.go` — сохранение секрета из ответа входа, `V4DeviceLogin`,
  очистка при `V4Logout`.
- `web/src/api.js` (`/api/account/device-login`), `web/src/App.jsx` — при старте, если аккаунта
  нет, одна попытка автовхода до показа формы.
- Тесты: `internal/app/app_device_login_test.go` (`TestDeviceLoginSync`,
  `TestDeviceLoginRejectedClearsSecret`, `TestDeviceLoginAlreadyAuthorized`).
- Проверки: `go vet ./...`, `go test ./...`, `npm test` (252), `npm run build` зелёные.

**Осознанные отличия от C1/C5:** секрет хранится в `config.json` (как и токен сессии, а не в
реестре) и отдельного тумблера нет — «Выйти» и есть «забыть устройство».
