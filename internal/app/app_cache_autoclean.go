package app

// runStartupCacheClean — автоочистка кешей при запуске (тумблер
// cache_autoclean в настройках). Выполняет тот же набор, что ручная
// «Очистить» в модалке «Кеш» (сеть: flushdns + верификация displaydns,
// Discord, WebView2) — общая функция clearCaches, без дублей. Тихо:
// в UI ничего не всплывает, только журнал по каждому кешу.
func (a *App) runStartupCacheClean() {
	if !a.cfg.GetCacheAutoclean() {
		return
	}
	_, lines := a.clearCaches("all")
	for _, l := range lines {
		a.log.Info("cache", "auto-clean: "+l)
	}
}
