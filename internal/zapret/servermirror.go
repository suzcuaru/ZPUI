package zapret

// Зеркало релизов запрета на сервере управления: ядро v4 само синхронизирует
// релизы Flowseal из GitHub и раздаёт их клиентам, которым GitHub недоступен.
// Эндпоинты публичные (как /updates/download): /updates/zapret (манифест),
// /updates/zapret/versions (список), /updates/zapret/download?id|version.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type serverZapretManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Notes   string `json:"notes"`
	Size    int64  `json:"size"`
}

type serverZapretVersion struct {
	Version   string `json:"version"`
	Notes     string `json:"notes"`
	CreatedAt string `json:"created_at"`
	Size      int64  `json:"size"`
}

type serverZapretVersionsResp struct {
	Versions []serverZapretVersion `json:"versions"`
}

// serverGet — GET к серверу управления с разбором плоского конверта
// {"status":"ok", ...}. Сервер недоступен/мусорный ответ — ошибка.
func serverGet(base, path string, out interface{}) error {
	if base == "" {
		return fmt.Errorf("сервер управления не настроен")
	}
	client := &http.Client{Timeout: 20 * time.Second}
	req, err := http.NewRequest("GET", strings.TrimRight(base, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("сервер вернул статус %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("разбор ответа сервера: %w", err)
	}
	if envelope.Error != "" {
		return fmt.Errorf("%s", envelope.Error)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("разбор ответа сервера: %w", err)
	}
	return nil
}

// serverManifest — последний опубликованный на сервере релиз запрета.
func (m *Manager) serverManifest() (*serverZapretManifest, error) {
	var man serverZapretManifest
	if err := serverGet(m.serverBaseURL(), "/updates/zapret", &man); err != nil {
		return nil, err
	}
	if man.Version == "" || man.URL == "" {
		return nil, fmt.Errorf("на сервере нет опубликованных версий запрета")
	}
	return &man, nil
}
