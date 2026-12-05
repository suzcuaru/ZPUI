package app

// GetComponents — каталог компонентов установки (R6): id, папка,
// установленная версия (version.txt — источник истины, R13), источник
// версии, наличие на диске. Единая точка данных для вкладки обновлений.
func (a *App) GetComponents() map[string]interface{} {
	if a.exeDir == "" {
		return errResp("каталог установки недоступен")
	}
	return okRespWithData(map[string]interface{}{"components": a.componentsSnapshot()})
}
