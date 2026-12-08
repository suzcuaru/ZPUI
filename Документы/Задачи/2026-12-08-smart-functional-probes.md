---
статус: выполнена
дата: 2026-12-08
---

# SMART: функциональные пробы, групповые критерии и модалка тюнера

Ранняя часть 2.1.7, делается вместе с 2.1.6. Дорожная карта: `2026-12-08-smart-roadmap.md`.

## Проблема

- `internal/smarttune/audit.go`: аудит проверяет только HTTP/TCP/TLS; `discord-udp` (голос) и `quic` выводятся косвенно через `infer_groups`, реальные UDP-пробы не делаются.
- `internal/zapret/probes.go`: video-проба считает успехом любой HTTP-ответ (даже 404) на `redirector.googlevideo.com/report_error`; фактическая доставка видео не проверяется.
- `internal/zapret/autoselectcfg.go`: `VideoPenalty=12`, `FreezePenalty=15` против 60 очков доступности → стратегия «отвечает, но видео не грузится» может выиграть у реально рабочей.
- `web/src/components/zapret/TuneModal.jsx`: нет по-протокольной картины, только фазы, лог и diff «было → стало».

## Цель

Тюнер выбирает конфиг по числу реально работающих групп (видео, голос, QUIC, web), а в модалке видно, что именно работает, а что деградировало.

## Требования

- R1. Видео: проба подтверждает фактическую доставку медиаданных googlevideo (диапазонный GET реального медиа-URL, ответ 200/206 с непустым телом). Если медиа-URL получить нельзя — статус degraded/unknown, а не ok.
- R2. Голос: UDP-проба до голосового эндпоинта Discord. Если достоверная проба невозможна в текущих условиях — честный unknown, а не ok.
- R3. QUIC: UDP-проба на 443 до публичного QUIC-эндпоинта с ожиданием ответа сервера.
- R4. Группа: `ok` только если доступность ок И все функциональные пробы группы ок; `degraded` если отвечает, но проба упала; `blocked` если недоступна.
- R5. Ранжирование кандидатов: сначала число `ok`-групп, затем балл; кандидат с упавшей видео-пробой не может быть выше кандидата с рабочей при прочих равных.
- R6. Модалка: таблица групп (доступность / функциональная проба / итог) и счётчик рабочих групп.
- R7. Обратная совместимость: `rules.json` v2 без новых ключей ведёт себя как раньше (значения по умолчанию).
- R8. Тесты: unit-тесты на классификацию групп и ранжирование; `go vet ./...`, `go test ./...`, `npm run build` проходят.

## Не-цели

- RNN/LSTM и обучение алгоритма (2.1.7).
- Игровой фильтр, DNS, порты, расширение списка мутируемых полей.
- Onyx GUI (2.2.0), декодирование/воспроизведение медиа.

## Критерии приёмки

- A1. Кандидат с `VideoChecked && !VideoOK` не может получить итоговый ранг выше кандидата с `VideoOK` при прочих равных.
- A2. Аудит возвращает отдельный статус для `discord-udp` и `quic` на основе реальных UDP-проб (или `unknown`, если проба не удалась).
- A3. Если UDP-проба голоса не проходит, группа `discord-udp` = blocked/degraded даже при рабочем `discord-tcp`.
- A4. TuneModal показывает по-групповую таблицу и число рабочих групп.
- A5. `go vet ./...`, `go test ./...`, `npm run build` проходят.
- A6. Без новых ключей в `rules.json` поведение и результаты старых тестов не меняются.

## План

- Backend (`zpui-go-dev`): `internal/zapret/probes.go` (видео/QUIC/UDP), `internal/zapret/score.go` + `autotest.go` (ранжирование по группам), `internal/smarttune/audit.go` (групповые статусы), `internal/smarttune/candidates.go` (учёт деградации), `internal/smarttune/rules.json` (опциональные ключи с дефолтами), тесты.
- Frontend (`zpui-react-dev`): `web/src/components/zapret/TuneModal.jsx`, i18n-строки, стили токенами.
- Оркестратор: бекап, `go vet`, `go test`, `npm run build`, финальный `build.bat`.

Риски: UDP-пробы нестабильны без ответа сети → честный `unknown`; YouTube может менять API → фолбэк в `degraded`.

## Таски

- [x] T1. Проба видео: реальный диапазонный GET медиа-URL.
- [x] T2. UDP-проба голоса Discord.
- [x] T3. UDP-проба QUIC.
- [x] T4. Групповые статусы ok/degraded/blocked/unknown в аудите.
- [x] T5. Ранжирование кандидатов по числу рабочих групп.
- [x] T6. По-групповая таблица в TuneModal + i18n.
- [x] T7. Unit-тесты.
- [x] T8. Верификация: vet/test/build.

## Итог

Дата: 2026-12-08. Статус: выполнена (T1–T8).

Что сделано:
- Реальные функциональные пробы видео, UDP-голоса Discord и QUIC вынесены за интерфейс `Prober` (`internal/zapret/probes.go`). Видео подтверждается диапазонным GET реального медиа-URL googlevideo (200/206 с непустым телом); если медиа-URL получить нельзя — degraded/unknown, а не ok.
- Групповые статусы ok/degraded/blocked/unknown в аудите (`internal/smarttune/audit.go`): ok только при рабочей доступности и успешной пробе; degraded — отвечает, но проба упала; blocked — недоступна; unknown — достоверной пробы нет. `infer_groups` остался фолбэком.
- Ранжирование кандидатов `CompareRank` (`internal/zapret/rank.go`): сначала число ok-групп, затем балл, затем рабочая видео-проба против упавшей.
- Аддитивные поля `groups`, `working_groups`, `total_groups` в статусе тюнера и событии `smart_tune:done` (`internal/smarttune/tuner.go`).
- Блок `probes` в `rules.json` с дефолтами для обратной совместимости (`internal/smarttune/rules.go`): `video`, `voice_target`, `quic_target`, `timeout_sec`. Старые правила v2 без новых ключей ведут себя как раньше.
- По-групповая таблица в модалке тюнера (`web/src/components/zapret/TuneModal.jsx`), строки i18n (`ru.json`/`en.json`), стили в `smart-panel.css`. `SmartPanel` не менялся.

Изменённые файлы:
- Backend: `internal/zapret/probes.go`, `manager.go`, `rank.go`, `single_check.go` (+ тесты); `internal/smarttune/rules.go`, `rules.json`, `audit.go`, `candidates.go`, `ranking.go`, `tuner.go` (+ тесты); `cmd/zliveprobe/main.go`.
- Frontend: `web/src/components/zapret/TuneModal.jsx`, `web/src/styles/smart-panel.css`, `web/src/locales/ru.json`, `web/src/locales/en.json`.

Отклонение от спеки:
- A3 сформулирован как blocked/degraded для упавшей голосовой пробы, но R2 требует «нет ответа → честный unknown». Реализация следует R2: таймаут UDP даёт unknown, а degraded получается при ответе или сетевой ошибке на сконфигурированном `voice_target`. По умолчанию `voice_target` пуст (публичного STUN голосовых серверов Discord нет), поэтому группа discord-udp по умолчанию честно unknown.

Проверки:
- `go vet ./...` — чисто.
- `go test ./...` — все пакеты ok.
- `npm run build` — успешно (1938 модулей).
- `build.bat` — успешно: `dist\2.1.5\ZPUI.exe` + `ZPUI-x86.exe`, build #86.
- QA отдельным прогоном не запускался.
