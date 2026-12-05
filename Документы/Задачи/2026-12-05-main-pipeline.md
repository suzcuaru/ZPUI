---
статус: выполнена
дата: 2026-12-05
---

# Конвейер веток: test = проверки, main = сборка + релиз + сервер

## Проблема / решение владельца (05.12, формулировка)
- `test` — хранение изменений и ручное тестирование работы программы; CI в test — ТОЛЬКО проверки (go vet/test/build, web build/test), без сборки артефактов. Сборка — локально на ПК (build.bat).
- `main` — стабильная ветка. Релиз = merge test → main → тег → CI тестирует, проект собирается, выкладывается в GitHub Release и на сервер обновлений.
- При сборке релиза обязательно подтягиваются свежие данные с сервера: листы исключений, DoH/DNS-листы, настройки автоподбора.
- В публичном репо не должно быть личных данных (адрес сервера, логины).

## Требования
- R1 (уточнено владельцем 05.12 вечером: «сборка только локальной»): ci.yml — ТОЛЬКО проверки go+web, windows-build джоба удалена совсем; на main релиз = собранная локально версия + исходники (release.yml из dist). ✅
- R2:release.yml (тег на main): упаковка из dist/<ver>/ → GitHub Release (✅ сделано) + **выкладка на сервер обновлений** (Setup+Update+плагин+changelog) из CI.
- R3 (решение владельца 05.12: «через батник»): выкладка — ЛОКАЛЬНО: release.bat спрашивает «Upload now?» и зовёт upload-update.bat (статус-кво, работает). Секреты в GitHub не добавляем.
- R4: при сборке (build.bat, локально перед релизом) с сервера подтягиваются и кладутся в payload **seed-файлы**: `exclusions.json` → skip-resources-system.txt (✅ сделано), `dns-providers.json` (DNS-провайдеры) и `autoselect.json` (настройки автоподбора) — в поставку, чтобы при первом старте клиент имел свежие данные даже без доступа к серверу/зеркалам.
- R5: go-часть: клиент при первом старте (или когда локальные версии устарели) читает seed-файлы из папки установки тем же кодом, что sync.pull/зеркала (`ApplyPull`), с защитой от отката версии.
- R6: личные данные: адрес/логин сервера — только в гитигнор-файлах (`tools/server.local.json`, `upload-update.bat` — оба игнорируются). ✅ сделано 05.12 (скрипты чисты, зеркало ZPUI-lists создано).

## Не-цели
- Полная сборка Wails/payload/zapret/подпись плагина внутри GitHub CI (нужны приватные ключи в Secrets, сборка ~20+ мин) — не сейчас; сборка остаётся локальной, CI — проверки+публикация.
- Автоматический merge test→main (владелец решает сам, helper — git-panel.bat).

## Критерии приёмки
- A1: push в test запускает только go+web джобы (windows-build skipped).
- A3: release из тега содержит Setup + portable + checksums; при недоступности сервера GitHub Release всё равно создаётся.
- A4: dist/<ver> содержит dns-providers.json и autoselect.json (seed), клиент при первом старте применяет их (версии видны в настройках).
- A5: в трекаемых файлах нет адреса сервера/логинов (проверка grep по git ls-files).

## Итог
05.12.2026 — выполнена:
- CI: windows-build удалён совсем (решение владельца «сборка только локальной»); go-джоба переведена на windows-latest (проект Windows-only — на Linux «build constraints exclude all Go files»); go test с ZPUI_TEST_NO_PAYLOAD=1 (3 теста pkginst требуют настоящий payload, в CI — заглушка).
- CI ДОСТРОЕН ДО ЗЕЛЁНОГО: #75 success (go vet/test/build + web build/test на ветке test). Дорога: web/package-lock.json не был в git → `git add -f`; правило gitignore `zapret/` молча ело internal/zapret (53 файла) и web/src/components/zapret (6 компонентов) — якорь `/zapret/` + whitelist; `build/windows/*` ел icon.ico (embed main.go) — убран; internal/updater additions (satellite/yandex_zapret) докоммичены; ветка синкнута с деревом (b929559).
- Сиды (R4/R5): build.bat → tools/update-lists.ps1 тянет с сервера exclusions (→ skip-resources-system.txt) + build\lists\dns-providers.json + autoselect.json (→ payload рядом с exe, x64/x86); клиент `internal/app/app_lists_seed.go` — seed-источник с наивысшим приоритетом в фолбэк-цепочке (до зеркал, независимо от updates_source), версионный гард, тихий пропуск при отсутствии/битом JSON; 4 теста. Багфикс: `config.Load` ранние ветки (свежий/битый config.json) не звали ensureDnsFiles → SetSystemProviders был no-op на первом старте; регресс `dns_fresh_start_test.go`.
- R3 = локальная выкладка (release.bat → upload-update.bat), секреты в GitHub не добавлялись.
- Личные данные: адрес сервера только в гитигнор-файлах; аудит git ls-files чист. ⚠️ ИСТОРИЯ репо содержит старые коммиты с адресом (до чистки) — скраб требует force-push, решение владельца не принято.
- web/dist и web/wailsjs вычтены из трекинга (артефакты).
## План
- Готово: R1, R2 (без R3), R6, exclusions-часть R4.
- Осталось: R4/R5 (go-dev: seed-чтение dns-providers/autoselect из папки установки) — после подтверждения владельцем; R3 — выбор А/Б.

## Таски
- [ ] T1 (владелец): выбор R3 — А (секреты в GitHub) или Б (локальная выкладка, статус-кво)
- [ ] T2 (go-dev): seed-чтение dns-providers.json/autoselect.json из папки установки (R4/R5)
- [ ] T3 (build.bat): копирование seed-файлов в payload (после T2)
- [ ] T4: верификация A1–A5
