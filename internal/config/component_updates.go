package config

// Режимы обновления компонентов (R12): карта component_updates в config.json.

const (
	ComponentUpdateAuto   = "auto"
	ComponentUpdateManual = "manual"
)

// GetComponentUpdates — копия карты режимов; отсутствующие компоненты
// трактуются как auto (дефолт, в файл не пишется).
func (c *Config) GetComponentUpdates() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]string, len(c.ComponentUpdates))
	for id, mode := range c.ComponentUpdates {
		out[id] = mode
	}
	return out
}

// ComponentUpdateMode — режим одного компонента (auto для незаданных).
func (c *Config) ComponentUpdateMode(id string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.ComponentUpdates[id] == ComponentUpdateManual {
		return ComponentUpdateManual
	}
	return ComponentUpdateAuto
}

// GetComponentGitFallback — чекбокс «git-фолбэк» компонентных обновлений;
// nil/вкл = включён (дефолт по спеке component-build-updates §3).
func (c *Config) GetComponentGitFallback() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ComponentGitFallback == nil || *c.ComponentGitFallback
}

// SetComponentGitFallback — запись чекбокса «git-фолбэк».
func (c *Config) SetComponentGitFallback(enabled bool) error {
	return c.Update(func(cfg *Config) {
		cfg.ComponentGitFallback = &enabled
	})
}

// SetComponentUpdateMode — запись режима компонента; unknown id не валидируется
// здесь (каталог знает только app), но режим нормализуется к auto/manual.
func (c *Config) SetComponentUpdateMode(id, mode string) error {
	if id == "" {
		return errInvalidComponentID
	}
	if mode != ComponentUpdateManual {
		mode = ComponentUpdateAuto
	}
	return c.Update(func(cfg *Config) {
		if cfg.ComponentUpdates == nil {
			cfg.ComponentUpdates = map[string]string{}
		}
		cfg.ComponentUpdates[id] = mode
	})
}

type constError string

func (e constError) Error() string { return string(e) }

const errInvalidComponentID = constError("пустой идентификатор компонента")
