---
статус: выполнена
дата: 2026-12-04
---

# GitHub: README 2.0, CI/CD, тестовая ветка, CI-вкладка в CRM

## Проблема
- README.md живой, но плоский: текстовая галерея в `<details>`, нет скриншота-обложки в шапке (первый экран — только бейджи), нет секции про zapret2/безопасность/сравнение с аналогами, нет бейджей CI.
- CI отсутствует: проверки (`go vet`, `go test`, `npm run build`) гоняются только локально перед коммитом (AGENTS.md §10). release.yml не собирает ничего — он только упаковывает закоммиченные бинарники.
- Ветка одна (`main`): все изменения попадают в основную ветку без промежуточной проверки/сборки.
- В CRM (ZPUI-Server/crm) нет ни одной интеграции с GitHub: состояние CI/CD и релизов видно только на github.com.

## Цель
- README продаёт проект с первого экрана (обложка-скриншот, живые бейджи, структурированные секции).
- Любой push в `test`/`main` и PR автоматически прогоняет vet/test/build — зелёный статус = «можно мерджить».
- Поток работы: разработка → ветка `test` (CI проверяет, собирается) → merge в `main` → тег `v*` → release.yml.
- В CRM появляется вкладка «CI/CD»: статусы последних workflow-запусков обоих веток, ветки, последние релизы — с одного экрана.

## Требования
- R1: README.md — обложка (dashboard.png крупно в шапке), актуальные бейджи (добавить CI-статус), секция «Как это работает» (zapret2, без прокси-серверов/трафик не уходит), секция «Для кого», обновлённая галерея, тёмная/светлая дружелюбность картинок (picture/dark-src где уместно).
- R2: новый `.github/workflows/ci.yml`: триггеры — push в `main` и `test`, pull_request в `main`; джобы:
  - ubuntu: Go-джоба (`go vet ./...`, `go test ./...`, `go build ./...`) и web-джоба (`cd web && npm ci && npm run build && npm test`);
  - windows-latest: сборка Windows-бинарников через Wails (x64) — артефакт `ZPUI.exe` выкладывается как artifact джобы (для ручной проверки, не для релиза).
- R2a (решение владельца 04.12): сборка Windows-бинарников в CI — теперь делаем (записано в AGENTS.md §10 как «release.yml не собирает»; ci.yml сборку делает, release.yml остаётся упаковщиком).
- R3: CI-бейдж в README шапки (actions/workflows/ci.yml).
- R4: ветка `test` создана и запушена; защита веток — владелец настраивает вручную на GitHub (spec фиксирует рекомендацию: `main` — не пушить напрямую без проверки, `test` — можно).
- R5: CRM-бекенд: `handlers_cicd.go` в ZPUI-Server/crm — `GET /api/cicd/status` (perm `infra.view`): последний запуск ci.yml на `main` и `test`, последние N (≤10) workflow-запусков (ветка, статус, вывод, время), последние релизы (тег, дата, черновик/пре-релиз). Данные — через GitHub REST `repos/suzcuaru/ZPUI/actions/runs?per_page=N` и `/releases`; токен опционален из env `GITHUB_TOKEN` (работает и для публичного репо). Ответ кэшируется на сервере (TTL 60 с) — GitHub rate-limit не исчерпывается.
- R6: CRM-фронт: вкладка `cicd` — страница `crm/web/src/pages/Cicd.jsx`, пункт в `NAV` (группа Инфраструктура, perm `infra.view`), локали ru/en, карточки: статус веток main/test (зелёный/красный/жёлтый-в-процессе + время последнего прогона), таблица последних запусков, список релизов со ссылками на GitHub. Поллинг через существующий `usePolling` (60 с).
- R7: release.yml не меняется (путь релиза не трогаем).

## Не-цели
- ~~Сборка Windows-бинарников в CI~~ — снято владельцем 04.12: ci.yml собирает x64-сборку как артефакт; полноценный релизный конвейер (Setup/Update/x86) остаётся локальным build.bat.
- Авто-мердж test→main (только ручной merge владельцем).
- Изменение release.yml/схемы релиза.
- Другие репозитории воркспейса (ZPUI-Server и т.д.) — только ZPUI; расширение на несколько репо — потом (в API оставить поле repo).

## Критерии приёмки
- A1: в README шапка содержит обложку-скриншот и CI-бейдж; бейджи/ссылки не битые.
- A2: push в `test` триггерит ci.yml; все джобы (go, web, windows-build) зелёные, у windows-джобы есть артефакт ZPUI.exe (проверка первого реального запуска — за владельцем, локально API GitHub из этой сети недоступен).
- A3: `GET /api/cicd/status` возвращает JSON со статусами обеих веток и релизами; без токена работает для публичного репо, с `GITHUB_TOKEN` — для приватного.
- A4: кэш: повторные запросы в пределах 60 с не бьют в GitHub API.
- A5: вкладка «CI/CD» видна в сайдбаре CRM у ролей с `infra.view`, локали ru/en без хардкод-строк.
- A6: `go build`/`go vet` crm и `npm run build` crm-web проходят.

## План
- Порядок: (1) README + ci.yml + ветка test (ZPUI); (2) CRM API (go-dev → ZPUI-Server); (3) CRM UI (react-dev); (4) верификация.
- Исполнители: zpui-go-dev — handlers_cicd.go + main.go маршруты; zpui-react-dev — Cicd.jsx + NAV + локали; README/ci.yml — doc-keeper/оркестратор (доки, не код продукта).
- Риски: GitHub API недоступен с VPS → нет (VPS за пределами РФ-блокировок, проверить curl на сервере); rate-limit без токена (60 req/ч) → кэш 60 с и один запрос на пуллинг; сеть локальной машины не открывает api.github.com → первый прогон CI проверяет владелец в браузере.

## Таски
- [ ] T1 README: обложка, CI-бейдж, секции «Как это работает»/«Для кого», свежая галерея
- [ ] T2 ci.yml (go + web джобы, триггеры main/test/PR)
- [ ] T3 ветка test: создать, запушить, рекомендация по branch protection в отчёте
- [ ] T4 crm: handlers_cicd.go + маршрут /api/cicd/status + кэш 60с + env GITHUB_TOKEN
- [ ] T5 crm-web: Cicd.jsx + NAV + PAGES + локали ru/en
- [ ] T6 верификация (A1–A6) + доки (README CRM ZPUI-Server, CHANGELOG-DEV)

## Итог
05.12.2026 — выполнена (полностью, с расширениями от владельца 04-05.12):
- T1 README: обложка-скриншот в шапке, CI-бейдж, секция «Как это работает» (zapret2, локально), строка про Telegram-прокси. В ветке `test`.
- T2 ci.yml: джобы go / web / windows-build (wails build + артефакт ZPUI.exe). Найденные ловушки чистой выгрузки: embed-ассеты отсутствуют (web/dist, payload.zip×2, тема) → готовятся шагом «Prepare embed assets»; third_party/go-webview2 (replace в go.mod) — из proxy.golang.org (go mod download сам ломается о replace; в апстриме тега v1.0.22 нет); heredoc в YAML нельзя (EOF не в нуле колонки). Статус: прогон #63 в работе.
- T3 ветка `test` запушена; PR-ссылку GitHub прислал; branch protection — вручную владельцем.
- T4+T5 CRM: `crm/handlers_cicd.go` + `GET /api/cicd/status` (perm infra.view, кэш 60с, GITHUB_TOKEN опционален) и вкладка `cicd` (Cicd.jsx, NAV, иконка, 31 ключ локалей ×2). go build/vet/test + npm run build зелёные; живой смоук API — обе ветки и релизы читаются.
- Расширения владельца (05.12): (1) `tools/upload-extension.ps1` — выкладка плагина в uploads/extension (crx+setup+manifest.json, notes = секция «## Extension v<ver>» CHANGELOG), вызов из upload-update.bat шагом [4/4]; (2) release.bat после тега спрашивает «Upload to update server now?» → upload-update.bat; (3) `git-panel.bat` — интерактивная панель (status/commit-test/merge-main/tag/push/switch) + неинтерактивные команды для агентов; (4) `tools/update-lists.ps1` + build.bat — свежий skip-лист с сервера при сборке (см. спеку 2026-12-04-build-lists-refresh.md).
- Отклонение от спеки: вместо «пред-релеизной выкладки» артефактов — перечисленное выше (требование владельца от 05.12).
