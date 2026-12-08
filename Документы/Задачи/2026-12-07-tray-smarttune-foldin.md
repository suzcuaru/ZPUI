---
статус: в работе   # код готов и проверен статикой; живая проверка (A1–A7) — за владельцем
дата: 2026-12-07
---

# Сворачивание компонентов: трей и SmartTune — внутрь ZPUI.exe; фиксы службы

## Проблема

1. **Компонентная механика себя не оправдала.** Трей (ZPUI-Tray.exe) и SmartTune (ZPUI-SmartTune.exe) — отдельные exe-компоненты с полным набором инфраструктуры: каталог (`internal/components/catalog.go`), бакеты pkginst, чек-лист вайтулистов из 5 мест (чистильщик 4 раза стирал компоненты, AGENTS.md §10), version.txt, карточки обновлений, хуки рестарта, цели сборки в двух репозиториях. Владелец 07.12: «делаем трей не как плагин, а как часть приложения; smarttune тоже как часть приложения».
2. **Связь панели через MCP.** Панель живёт на poll 200 мс через HTTP MCP `127.0.0.1:8930` (3 инструмента из 41) с Bearer component_key — лишний сетевой слой и зависимость от всегда-включённого MCP-сервера там, где нужен локальный IPC (владелец: «по хорошему нужно избавляться от связи через MCP»).
3. **Служба ZPUI мертва на живой машине (диагноз 07.12 по логам живой установки; уточнён по ходу работы):**
   - `repair start: %1 is not a valid Win32 application` при каждом старте (zapret_logs 02:01:31, 10:17:10). Корень: `zsvc/install.go` пишет ImagePath **без кавычек** (`C:\Program Files\ZPUI\components\service\ZPUI-Service.exe`), а в корне диска лежит файл-мусор **`C:\Program` (118 байт)** — SCM разбирает путь по пробелам и первым запускает его. Сам бинарник службы валиден. Мусор создан **в 01:19** локальным деплой-скриптом трея (bat\deploy-tray-local.bat, уже удалён): `echo ... > C:\Program Files\...` без кавычек — та же ловушка cmd. Служба умерла в 02:01. Цепочка repair → 193 → upgrade → 193 → «did not answer ping» совпадает с кодом `svcEnsureInstalled`.
   - Шторм «SMART: ImagePath/файл аргументы разошлись» **каждые 2 секунды** (каждый опрос UI зовёт `SmartAppliedCheck`). Уточнение: кавычки сравнение **уже** снимало; настоящий корень — чекер рендерил файл стратегии с захардкоженным режимом ipset `loaded` (`smart_constructor.go` `fileArgsLine`), а установщик службы подставляет реальный режим из конфига. На машине владельца `ipset_mode = none`: дифф слепка — ровно 4 токена `ipset-mode-none.txt` против `ipset-all.txt` при 135 = 135. То есть служба стояла **правильно**, а проверка вечно врала «не применено». Дедупа слепка не было вовсе.
   - Переустановки 02:04–02:07: пять из шести — штатные замеры тюнера (каждый кандидат = переустановка службы, так и задумано). Настоящий дефект — один: **автосмена** посреди прогона тюнера (02:06:27 ушла в SIMPLE FAKE ALT2, через 12 с тюнер вернул SMART): автосмена не знала о работающем тюнере.
   - Осиротевшие процессы: ZPUI-SmartTune.exe от 02:01 пережил рестарт приложения (родитель мёртв); новая сессия логирует «auto-mode module launched», но живой процесс — прошлой сессии.

## Цель

Один поставляемый exe ZPUI: трей-панель и SmartTune живут внутри приложения, без компонентной инфраструктуры и без MCP-связи панели. Служба ZPUI стартует на любой машине независимо от мусорных файлов в корне диска; журнал перестаёт штормить.

## Требования

- **R1.** Панель — часть приложения: артефакта ZPUI-Tray.exe больше не существует; окно панели поднимается самим ZPUI.exe (второй процесс того же exe, флаг `--traypanel`).
- **R2.** Панель ↔ приложение общаются локальным IPC (named pipe), без HTTP/MCP и без токенов; MCP-сервер сохраняется как есть для внешней диагностики (агентские 41 инструментов, включая 3 tray-инструмента).
- **R3.** Семантика иконки — как утверждено 06.12: ЛКМ = тоггл видимости окна ZPUI, ПКМ = тоггл панели у курсора; иконка всегда живёт в ZPUI.exe, handoff-механика передачи иконки плагину снесена.
- **R4.** Панель переживает смерть приложения: офлайн-режим с LaunchZPUI; при поднятии ZPUI панель сама возвращается в online (без перезапуска панели).
- **R5.** Компонентная механика tray и smarttune вырезана целиком: каталог, pkginst-бакеты/EnsureFromVersionInfo, knownComponents, хуки стоп/старт, карточки ComponentUpdateCard в настройках, `component_updates`-записи, поля tray/smarttune в versions.txt и собираемом versions.json, цели/секции сборки в ZPUI и ../ZPUI-Tray. Старые папки `components\tray`, `components\smarttune` у пользователей сносятся штатным чистильщиком (после удаления из knownComponents они становятся «неизвестными»), осиротевшие ZPUI-Tray.exe/ZPUI-SmartTune.exe добиваются при старте новой версии.
- **R6.** SmartTune авто-режим — фоновая логика ZPUI.exe (горутина), отдельного ZPUI-SmartTune.exe нет; API биндинги и UI SmartTune сохраняются.
- **R7.** ImagePath службы ZPUI пишется в кавычках во всех местах установки (устойчиво к `C:\Program`).
- **R8.** SMART-проверка ImagePath/аргументов службы рендерит файл стратегии той же логикой, что установщик (реальный режим ipset и порты) — ложного «не применено» нет; слепок расхождения и предупреждение пишутся при изменении расхождения, при неизменном — не чаще раза в минуту (шторма нет). Автоматическая переустановка из проверки НЕ делается (см. отклонение D3): reconcile остаётся пользовательским — кнопкой применения в конструкторе.
- **R9.** Установку/смену службы и стратегии ведёт один контур с существующими гардами (selectionRunning, cooldown автосмены); автосмена не срабатывает во время прогона тюнера SMART (его замеры перестанавливают службу под кандидатов).
- **R10.** UI панели внешне не меняется: тот же билд `dist/index.html` проекта ../ZPUI-Tray, стиль, имена действий/настроек по PROTOCOL.md §4.

## Не-цели

- tgproxy и extension остаются компонентами (их механику не трогаем).
- MCP-сервер не демонтируется; порт 8930, component_key, скилл zpui-mcp — без изменений.
- Классическое ПКМ-меню иконки (Открыть/Перезапустить/Выход) не возвращается — семантика 06.12 остаётся.
- Дизайн, вёрстка и функциональный состав панели не меняются.
- Каналы обновления компонентов (сервер/git/Яндекс) не ревизуются — только удаление записей tray/smarttune.
- Драйв ipset-mode-none/ipset-all (какой режим «правильный») — не продуктовое решение этой спеки: чинится сравнение и reconcile, источник истины — рендер стратегии.

## Критерии приёмки

- **A1.** После установки пакета: папок `components\tray`, `components\smarttune` нет (чистильщик снесла), процессов ZPUI-Tray.exe/ZPUI-SmartTune.exe нет, `versions.json` без полей tray/smarttune.
- **A2.** ПКМ по иконке ZPUI.exe — панель 350×450 у курсора; повторный ПКМ и клик вне панели — прячется; ЛКМ — тоггл окна ZPUI (в т.ч. из скрытого в трей состояния).
- **A3.** Все действия панели (engine start/stop, dns/socks/tg, set_strategy, autostart, настройки tray_settings_set, перезапуск/выход/полный выход) работают через локальный IPC; в панели нет обращений к 127.0.0.1:8930.
- **A4.** Гибель/закрытие ZPUI НЕ кнопками панели: панель остаётся, показывает офлайн-режим; LaunchZPUI поднимает приложение; панель возвращается в online без перезапуска. «Выход»/«Выключить всё» **из панели** закрывают и панель (решение владельца 06.12 — иконка жила в приложении).
- **A5.** MCP-сервер на 8930 работает, `tray_get_state` и агентские инструменты отвечают (скилл zpui-mcp).
- **A6.** При наличии файла `C:\Program` в корне служба ZPUI устанавливается, стартует и отвечает на ping (существующая установка чинится сама: канонизация конфига SCM при старте переписывает ImagePath в кавычках).
- **A7.** В конструкторе SMART при режиме ipset none/any статус «применено» (а не «нужна переустановка»); при реальном рассинхронизме предупреждение пишется не чаще раза в минуту; автосмена не меняет стратегию, пока идёт тюнер.
- **A8.** `go vet ./...`, `go test ./...`, `cd web && npm run build` — зелёные; `build.bat` собирает пакет без ZPUI-Tray.exe/ZPUI-SmartTune.exe.

## План

Заполняется после утверждения. Исполнители: zpui-go-dev (T1–T4), zpui-react-dev (T5–T6).

### Архитектура панели (вместо MCP)

- **Каналы (два named pipe, паттерн — zsvc):**
  - `\\.\pipe\zpui-tray-bridge` — сервер в главном ZPUI.exe, клиент в панели: данные. Методы повторяют contract PROTOCOL.md §4: `get_state` (shape `mcpTrayState`, app_tray_mcp.go:35-69), `action {name, arg}` (канон `runTrayAction`, app_tray_mcp.go:182-282), `settings_set {key, value}` (app_tray_settings.go). Реюз существующих обработчиков — диспетчер тонкий.
  - `\\.\pipe\zpui-tray-panel` — сервер в панели, клиент в главном приложении: управление. Команды: `toggle` / `show` / `hide` (панель сама позиционирует у курсора и ре-апплаит TOOLWINDOW), `quit`.
- **Процесс панели:** `ZPUI.exe --traypanel`: пропускает `singleinstance.Check`, берёт свой мьютекс `Local\ZPUI-Tray-Panel` (keep-alive handle — ловушка 06.12), WebView2-профиль `%LOCALAPPDATA%\ZPUI-Tray\WebView2` (как у trayapp — отдельный от основного), окно 350×450 frameless StartHidden HideWindowOnClose, вне taskbar/alt-tab (TOOLWINDOW при каждом показе), LL-хук «клик вне → hide». Спавн — `executil.DetachedCmd` из трея, переживает смерть родителя (R4).
- **Код:** host-часть `cmd/trayapp` переезжает в `internal/traypanel` (окно, позиционирование, LL-хук, tray-icon-хелперы не нужны — иконка в главном). `cmd/trayapp` удаляется. injectedFS с инжектом `__TRAY_MCP` не нужен — Wails-биндинги; если кастомный fs останется — сохранить io.EOF-семантику (регресс «чёрной панели» 07.12, тест-паттерн cmd/trayapp/injected_fs_test.go).
- **Иконка:** остаётся в `internal/tray`; снос handoff-блока (tray.go:22-26, 105-107, 125-138, 155-166, 389-491 — EnsureTrayPluginLaunched, handoffLoop, maybeRelaunchPlugin, TrayPluginRunning, TrayInstanceMutex, handoffIconState); ЛКМ → тоггл окна (порт toggleZPUIWindow из cmd/trayapp/trayicon_windows.go:408-457), ПКМ → мьютекс панели есть → pipe `toggle`, нет → спавн `--traypanel`.
- **Фронт панели (../ZPUI-Tray):** в `src/mcp/client.js` транспорт fetch-MCP меняется на `window.go.traybridge.*` (get_state/action/settings_set 1:1, те же таймауты/backoff-цикл опроса App.jsx:96-121 сохраняется); нативные кнопки OfflineView/LaunchZPUI — прямым запуском ZPUI.exe рядом с панелью; файл `mcp-tray-client.js` legacy-адаптер и инжект-ветка умирают. Сборка ../ZPUI-Tray отдаёт только `dist/index.html` (exe-сборка из её build.bat удаляется), embed в ZPUI (internal/traypanel/assets).
- **Lifecycle:** Shutdown ZPUI панель не трогает (R4); KillApps pkginst добавляет `ZPUI.exe --traypanel`-процессы автоматически (образ ZPUI.exe уже в списке); при старте новая версия добивает осиротевшие ZPUI-Tray.exe (transient, пара релизов).

### SmartTune

Разведка (07.12): движок тюнера целиком уже в ZPUI.exe (`internal/smarttune`, DI через Options, биндинги app_api_smart_tune.go, сэмплы в `smart_tune_samples`, профиль per-ASN в `<dataDir>\providers\<slug>\smart-tune.json`). Exe-компонент — только «авто-пилот» (~200 строк): такт с правилами auto.json, проверка доступности/движка через MCP `tray_get_state`, запуск тюнера через `smart_tune_start`. Персистентного состояния у exe нет — разрыва данных при folding нет.

- **Авто-пилот внутрь exe:** `internal/smarttune/automode.go` — горутина на App: такт `check_interval_min` (дефолт auto.json: 15 мин), условия — доступность `< retune_if_below` (70) / плановый ретюн `retune_interval_hours` (48 ч) / деградация не чаще 1 раза в час, часы тишины `quiet_hours [1,7)` (порт `quietNow` из ZPUI-SmartTune/cmd/smarttune/auto_rules.go:53), гард `Tuner.Running()` вместо MCP `smart_tune_status`; `watchTune` не нужен (тот же процесс, события `smart_tune:*` уже в UI).
- **Правила auto.json → config.json:** новая секция `smart_auto` в `internal/config/smart_prefs.go` (check_interval_min, retune_interval_hours, retune_if_below, quiet_hours) с дефолтами = текущий auto.json; UI для секции не делаем (не-цель). `smart.auto_enabled`-тумблер не добавляем (exe-версия работала всегда, где установлена).
- **rules.json:** цепочка поиска в `internal/smarttune/rules.go:87-91` теряет первый источник (`components\smarttune\rules.json`) — остаётся `<exeDir>\rules.json` (не устанавливается) → встроенный `//go:embed rules.json`. Обновляемость правил без обновления приложения теряется (принято, см. Не-цели).
- **Умирает:** весь соседний проект ../ZPUI-SmartTune (cmd/smarttune, auto.json, MCP-клиент с порт-сканом 8930..9020, мьютекс `Local\ZPUI-SmartTune-Module`), спавн-горутина `main.go:394-408`, строки компонента в pkginst (payloadTree :267-269, payloadComponentDirs :393-394, keepComponentNewer/smarttune.keep :330-344, :755-791, payloadSmarttuneVersion :1193-1220), каталог catalog.go:37, knownComponents app_cleanup.go:45, componentsdist.go:24,70, github_components.go:35, versions.txt `smarttune=`, build.bat-плумбинг, build-project.bat:133-146, SettingsPage-карточка.
- **Сохраняется в KillApps (pkginst.go):** `ZPUI-SmartTune.exe` и `ZPUI-Tray.exe` остаются в списке taskkill установщика на пару релизов (добивание старых установок); плюс transient-добивание при старте ZPUI.
- **Тесты:** pkginst smarttune_extract_test.go — умирает/перерабатывается (компонентной упаковки больше нет); app_api_smart_tune_test.go, smart_prefs_test.go, smarttune_test.go — переживают (TestRulesSources — правка путей).

### Служба

### Служба

- `zsvc/install.go`: `BinaryPathName` всегда в кавычках (`"` + abs + `"`), оба пути (UpdateConfig и CreateService); проверить всех писателей ImagePath (pkginst, updater-repair — должны идти через Install).
- SMART-проверка: найти чекер «ImagePath/файл аргументы разошлись» (smart-mismatch.log), нормализовать сравнение (снять кавычки с обеих сторон), reconcile одной установкой при устойчивом рассинхроне, дедуп лога (одно событие на изменение + повтор не чаще 1/мин).
- Писатели: аудит InstallService/SetStrategy вызовов (zapret manager / autoselect / smarttune), гарды selectionRunning + cooldown.

## Таски

- [ ] T1 (go-dev): pipe-мост — `internal/traybridge` (сервер в главном exe) + `internal/traypanel` (процесс `--traypanel`, клиент) + main.go-ветка; реюз mcpTray* обработчиков; контракт биндингов: `window.go.traybridge.{GetState() string, Action(name, arg string) string, SettingsSet(key, value string) string}` (те же JSON-shape, что у MCP-инструментов; Wails-инжект runtime в окно панели).
- [ ] T2 (go-dev): internal/tray — снос handoff-блока, ЛКМ = тоггл окна ZPUI, ПКМ = спавн/pipe-тоггл панели; удаление cmd/trayapp; lifecycle панели: bridge offline > 60 с при скрытом окне → выход процесса; pipe `quit`.
- [ ] T3 (go-dev): SmartTune внутрь exe — `internal/smarttune/automode.go` + `smart_auto` в config + снос спавна main.go:394-408 + добивание осиротевших ZPUI-SmartTune.exe/ZPUI-Tray.exe при старте.
- [ ] T4 (go-dev): компонент-вырезание tray/smarttune (catalog, pkginst, cleanup, components_updates, componentsdist, github_components, versions.txt/json, build.bat, build-project.bat, ../ZPUI-Tray/build.bat без exe) + фиксы службы (R7–R9: кавычки ImagePath, SMART-чекер нормализация+дедуп+reconcile, аудит писателей).
- [ ] T5 (react-dev, ../ZPUI-Tray): транспорт `src/mcp/client.js` → `window.go.traybridge.*` (тот же JSON-parse путь), нативные кнопки → traybridge (LaunchZPUI — прямой спавн), снос стенд-режима/`__TRAY_MCP`-веток, сборка только `dist/index.html`; PROTOCOL.md — транспорт-раздел.
- [ ] T6 (react-dev, web): SettingsPage COMP_UPD_IDS/COMP_NAME_KEYS без tray/smarttune, локали.
- [ ] T7 (хвост, за владельцем): серверная запись — `ZPUI-Server\core\components_updates.go:34` componentIDs без tray/smarttune; правка готовится, push=автодеплой — только с явного ОК владельца.
- [ ] T8 (doc-keeper): CHANGELOG/CHANGELOG-DEV, Документы (Архитектура/Функции/Бизнес-логика), AGENTS.md §3/§10/§14, PROTOCOL.md/CHECKLIST.md ../ZPUI-Tray, закрытие спеки.

## Итог

(заполняется по завершении)
