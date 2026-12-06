package config

// Тумблер «Авто-установка обновлений» (дополнение владельца 05.12 к спеке
// component-build-updates): при ВКЛ цикл проверок скачивает и ставит всё
// доступное (компоненты сразу, приложение — стейдж с применением при
// следующем запуске); при ВЫКЛ — только проверка и показ в панели.

// GetAutoInstallUpdates — тумблер авто-установки обновлений (дефолт false).
func (c *Config) GetAutoInstallUpdates() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.AutoInstallUpdates
}

// SetAutoInstallUpdates — запись тумблера авто-установки.
func (c *Config) SetAutoInstallUpdates(enabled bool) error {
	return c.Update(func(cfg *Config) {
		cfg.AutoInstallUpdates = enabled
	})
}
