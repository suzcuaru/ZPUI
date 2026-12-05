package app

// WARP (Cloudflare) — API-слой: статус и ручной тумблер туннеля.
// Автовключение не предусмотрено: VPN меняет маршрутизацию всего трафика.

import (
	"context"
	"strconv"

	"zpui/internal/database"
)

func boolStr(b bool) string { return strconv.FormatBool(b) }

// GetWarpStatus — доступность бэкендов (WireGuard/warp-cli), регистрация,
// факт подключения.
func (a *App) GetWarpStatus() map[string]interface{} {
	st := a.warp.Status(context.Background())
	return okRespWithData(map[string]interface{}{
		"available":   st.Available,
		"backend":     st.Backend,
		"registered":  st.Registered,
		"connected":   st.Connected,
		"detail":      st.Detail,
		"config_hint": st.ConfigHint,
	})
}

// ToggleWarp — включить/выключить WARP-туннель. Конфиг регистрации
// персистится в БД (warp_cfg_json) — регистрация однократна.
func (a *App) ToggleWarp(on bool) map[string]interface{} {
	st, err := a.warp.SetEnabled(context.Background(), on)
	if err != nil {
		a.log.Warn("warp", "toggle "+boolStr(on)+": "+err.Error())
		return errResp(err.Error())
	}
	if b := a.warp.Saved(); b != nil {
		_ = database.SetFlag("warp_cfg_json", string(b))
	}
	a.log.Info("warp", "warp "+boolStr(on)+": backend="+st.Backend+" connected="+boolStr(st.Connected))
	return okRespWithData(map[string]interface{}{
		"connected": st.Connected,
		"backend":   st.Backend,
		"detail":    st.Detail,
	})
}
