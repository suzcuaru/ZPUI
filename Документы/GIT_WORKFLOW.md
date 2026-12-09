# Git Workflow для ZPUI

## Версионирование

- **ZPUI core**: версия в `versions.txt` (поле `zpui`), бампится вручную. При сборке инжектится ldflags: `-X main.version=$VER`.
- **report**: версия там же (поле `report`); `tgproxy` — константа в пакете (поле `tgproxy` в versions.txt, инжектится ldflags).
- **Теги**: `v<major>.<minor>.<patch>` (напр. `v1.7.0`).
- **Локальная сборка** (`build.bat`): читает `versions.txt` без автоинкремента, не зависит от git-тегов.

## Формат коммитов

В проекте принят стиль conventional commits. Сообщение на русском или английском — кратко и по делу.

```
feat:       новая фича
fix:        багфикс
chore:      служебное (билд, CI, AGENTS, докер)
refactor:   рефакторинг без изменения поведения
docs:       документация (README и т.п.)
```

Примеры:
```
feat: per-category debug mode, availability module, LogDrawer redesign
fix: selfupdate.exe survives parent kill via CREATE_BREAKAWAY_FROM_JOB
chore: bump version to 1.0.52
refactor: extract availability checker from GetResourceStatus
```

## Команды

### Посмотреть статус изменений
```
git status --short
```

### Просмотр лога
```
git log --oneline -5
git log --oneline -10
```

### Просмотр тегов
```
git tag --list
git tag --list 'v*'
```

### Сделать коммит
```
git add -A
git commit -m "feat: описание изменения"
```

### Тег релиза

Тег ставит `release-github.bat` (`v<версия>`) и пушит его вместе с `main`. Ручные команды нужны только для отката:

```
git tag -d v1.1.1                          # локально
git push origin --delete v1.1.1            # на GitHub
```

## Процесс релиза

1. Вносишь изменения в код
2. Прогоняешь проверки локально (`go vet ./...`, `go test ./...`, `cd web && npm run build`)
3. `build.bat` → `dist/<версия>/` (ZPUI.exe, ZPUI-x86.exe, versions.json), затем `build-project.bat` → Setup + Update + checksums
4. `release-github.bat [версия]` (только из `main`, требует `gh auth login`): коммит `vX.Y.Z`, тег, push, сборка portable zip и `gh release create` с ассетами `checksums.sha256`, `ZPUI-<v>-portable.zip`, `ZPUI-Setup-<v>.exe`, `ZPUI-Update-<v>.exe`. Описание — раздел `## vX.Y.Z` CHANGELOG; два архива исходников GitHub создаёт сам.
5. На **Яндекс.Диск** заливаешь вручную (канал обновлений): установщик + `checksums.sha256` в корень папки; `components/report/` — при изменении модуля. Папки версий не создаются.
6. Обновления пользователей: приложение проверяет версии при запуске — zapret качает с Яндекс.Диска или GitHub, установщик ZPUI — только с Яндекс.Диска.

Выпускать релиз можно только через `release-github.bat` из локально собранных артефактов. GitHub Actions в проекте удалены; сборка и проверки выполняются локально.
