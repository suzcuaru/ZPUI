package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"zpui/internal/database"
	"zpui/internal/updater"
)

// РђРІС‚Рѕ-СѓСЃС‚Р°РЅРѕРІРєР° РѕР±РЅРѕРІР»РµРЅРёР№ РїСЂРёР»РѕР¶РµРЅРёСЏ (РґРѕРїРѕР»РЅРµРЅРёРµ РІР»Р°РґРµР»СЊС†Р° 05.12): РїСЂРё
// РІРєР»СЋС‡С‘РЅРЅРѕРј С‚СѓРјР±Р»РµСЂРµ С†РёРєР» РїСЂРѕРІРµСЂРѕРє СЃРєР°С‡РёРІР°РµС‚ С‚РёС…РёР№ СѓСЃС‚Р°РЅРѕРІС‰РёРє РІ
// updates\staged РєР°С‚Р°Р»РѕРіР° РґР°РЅРЅС‹С…; РїСЂРёРјРµРЅРµРЅРёРµ вЂ” РїСЂРё РЎР›Р•Р”РЈР®Р©Р•Рњ Р·Р°РїСѓСЃРєРµ ZPUI:
// СѓСЃС‚Р°РЅРѕРІС‰РёРє Р·Р°РїСѓСЃРєР°РµС‚СЃСЏ Wait-Process-РїРѕРјРѕС‰РЅРёРєРѕРј РґРѕ РёРЅРёС†РёР°Р»РёР·Р°С†РёРё
// (РєР°Рє ApplyZPUISetup). РџСЂРё Р’Р«РљР› вЂ” С‚РѕР»СЊРєРѕ РїСЂРѕРІРµСЂРєР° Рё РїРѕРєР°Р· РІ РїР°РЅРµР»Рё.

// stagedUpdatesDir вЂ” РєР°С‚Р°Р»РѕРі СЃС‚РµР№РґР¶Р° СѓСЃС‚Р°РЅРѕРІРєРё РїСЂРёР»РѕР¶РµРЅРёСЏ.
func (a *App) stagedUpdatesDir() string {
	return updater.StagedUpdatesDir(a.cfg.DataDir())
}

// applyStagedUpdateOnStartup вЂ” СЂР°РЅРЅРёР№ С…СѓРє Startup: СЃС‚РµР№РґР¶-СѓСЃС‚Р°РЅРѕРІС‰РёРє РЅРѕРІРµРµ
// С‚РµРєСѓС‰РµР№ РІРµСЂСЃРёРё вЂ” Р·Р°РїСѓСЃРєР°РµРј РїРѕРјРѕС‰РЅРёРєР° Рё Р·Р°РєСЂС‹РІР°РµРј РїСЂРёР»РѕР¶РµРЅРёРµ; С„Р°Р№Р» С‚РѕР№ Р¶Рµ
// РёР»Рё Р±РѕР»РµРµ СЃС‚Р°СЂРѕР№ РІРµСЂСЃРёРё вЂ” РјСѓСЃРѕСЂ РѕС‚ РїСЂРѕС€Р»РѕРіРѕ РїСЂРёРјРµРЅРµРЅРёСЏ, С‡РёСЃС‚РёРј.
func (a *App) applyStagedUpdateOnStartup() {
	path, ver := updater.FindStagedSetup(a.stagedUpdatesDir())
	if path == "" {
		return
	}
	if updater.StagedSetupAction(ver, a.version) != "apply" {
		if err := os.Remove(path); err == nil {
			a.log.Info("updater", "staged "+ver+" СѓР¶Рµ РїСЂРёРјРµРЅС‘РЅ вЂ” С„Р°Р№Р» СѓРґР°Р»С‘РЅ")
		}
		return
	}
	a.log.Info("updater", "staged-СѓСЃС‚Р°РЅРѕРІС‰РёРє "+ver+" вЂ” РїСЂРёРјРµРЅСЏСЋ: РїРѕРјРѕС‰РЅРёРє Р·Р°РїСѓС‰РµРЅ, РїСЂРёР»РѕР¶РµРЅРёРµ Р·Р°РєСЂС‹РІР°РµС‚СЃСЏ")
	database.InsertActionLog(&database.ActionLog{
		Category: "updater",
		Action:   "staged_apply",
		Details:  "РђРІС‚Рѕ-СѓСЃС‚Р°РЅРѕРІРєР°: РїСЂРёРјРµРЅРµРЅРёРµ СЃС‚РµР№РґР¶-СѓСЃС‚Р°РЅРѕРІС‰РёРєР° " + ver,
	})
	if err := spawnWaitAndStart(path); err != nil {
		a.log.Error("updater", "staged apply: РїРѕРјРѕС‰РЅРёРє РЅРµ Р·Р°РїСѓСЃС‚РёР»СЃСЏ: "+err.Error())
		return
	}
	a.safeGo(func() {
		time.Sleep(500 * time.Millisecond)
		a.Quit()
	})
}

// stageZPUIUpdate вЂ” Р°РІС‚Рѕ-СЃРєР°С‡РёРІР°РЅРёРµ С‚РёС…РѕРіРѕ СѓСЃС‚Р°РЅРѕРІС‰РёРєР° РЅР°Р№РґРµРЅРЅРѕРіРѕ РѕР±РЅРѕРІР»РµРЅРёСЏ
// Рё СЃС‚РµР№РґР¶ РІ updates\staged. Р РµСЋР· СЃСѓС‰РµСЃС‚РІСѓСЋС‰РµРіРѕ download-РїСѓС‚Рё (РїР»Р°РЅС‹
// zpuiSourcePlans, dest РІ %TEMP%), Р·Р°С‚РµРј РїРµСЂРµРЅРѕСЃ РІ СЃС‚РµР№РґР¶-РєР°С‚Р°Р»РѕРі.
// Р’С‹Р·С‹РІР°РµС‚СЃСЏ РёР· С†РёРєР»Р° РїСЂРѕРІРµСЂРѕРє С‚РѕР»СЊРєРѕ РїСЂРё РІРєР»СЋС‡С‘РЅРЅРѕРј С‚СѓРјР±Р»РµСЂРµ.
func (a *App) stageZPUIUpdate(latest string) {
	// РЈР¶Рµ СЃСЃС‚РµР№РґР¶РµРЅРѕ С‚РѕР№ Р¶Рµ РёР»Рё Р±РѕР»РµРµ РЅРѕРІРѕР№ РІРµСЂСЃРёРё вЂ” РЅРµ РїРµСЂРµРєР°С‡РёРІР°РµРј.
	if p, v := updater.FindStagedSetup(a.stagedUpdatesDir()); p != "" && !updater.IsNewer(latest, v) {
		a.log.Info("updater", "staged "+v+" СѓР¶Рµ РіРѕС‚РѕРІ вЂ” РїСЂРѕРїСѓСЃРє СЃРєР°С‡РёРІР°РЅРёСЏ")
		return
	}
	// Р СѓС‡РЅРѕРµ СЃРєР°С‡РёРІР°РЅРёРµ/СѓСЃС‚Р°РЅРѕРІРєР° РёРґСѓС‚ вЂ” С‚Р°РєС‚ РїСЂРѕРїСѓСЃРєР°РµС‚СЃСЏ.
	if !downloadMu.TryLock() {
		return
	}
	defer downloadMu.Unlock()

	plans, lastErr, noUpdate := a.zpuiSourcePlans(a.cfg.GetUpdatesSource())
	if noUpdate || len(plans) == 0 {
		msg := "РёСЃС‚РѕС‡РЅРёРєРё РЅРµРґРѕСЃС‚СѓРїРЅС‹"
		if lastErr != "" {
			msg = lastErr
		}
		a.log.Warn("updater", "auto-install: РїР»Р°РЅ РЅРµ РїРѕСЃС‚СЂРѕРµРЅ вЂ” "+msg)
		return
	}
	plan := plans[0]
	a.log.Info("updater", "auto-install: СЃРєР°С‡РёРІР°РЅРёРµ "+plan.version+" ("+plan.source+")")
	emitDownload(a, "ZPUI", "starting", 0, 0, 0)

	res, err := plan.run(func(pct int, dl, total int64) {
		emitDownload(a, "ZPUI", "downloading", pct, dl, total)
	})
	if err != nil {
		a.log.Warn("updater", "auto-install: СЃРєР°С‡РёРІР°РЅРёРµ РЅРµ СѓРґР°Р»РѕСЃСЊ: "+err.Error())
		emitDownloadDone(a, "ZPUI", map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}

	dir := a.stagedUpdatesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.log.Warn("updater", "auto-install: СЃС‚РµР№РґР¶-РєР°С‚Р°Р»РѕРі: "+err.Error())
		os.Remove(res.DestPath)
		return
	}
	dest := filepath.Join(dir, filepath.Base(res.DestPath))
	os.Remove(dest)
	if err := os.Rename(res.DestPath, dest); err != nil {
		// %TEMP% Рё РєР°С‚Р°Р»РѕРі РґР°РЅРЅС‹С… РЅР° СЂР°Р·РЅС‹С… РґРёСЃРєР°С… вЂ” rename РЅРµ РїСЂРѕС…РѕРґРёС‚, РєРѕРїРёСЏ.
		if err := copyFileStream(res.DestPath, dest); err != nil {
			a.log.Warn("updater", "auto-install: СЃС‚РµР№РґР¶: "+err.Error())
			os.Remove(res.DestPath)
			return
		}
		os.Remove(res.DestPath)
	}

	a.log.Info("updater", "auto-install: СѓСЃС‚Р°РЅРѕРІС‰РёРє "+plan.version+" СЃСЃС‚РµР№РґР¶РµРЅ вЂ” РїСЂРёРјРµРЅРёС‚СЃСЏ РїСЂРё СЃР»РµРґСѓСЋС‰РµРј Р·Р°РїСѓСЃРєРµ")
	database.InsertActionLog(&database.ActionLog{
		Category: "updater",
		Action:   "staged_download",
		Details:  "РђРІС‚Рѕ-СѓСЃС‚Р°РЅРѕРІРєР°: СѓСЃС‚Р°РЅРѕРІС‰РёРє " + plan.version + " (" + plan.source + ") СЃСЃС‚РµР№РґР¶РµРЅ",
	})
	emitDownloadDone(a, "ZPUI", map[string]interface{}{
		"ok":      true,
		"version": plan.version,
		"source":  plan.source,
		"staged":  true,
	})
}

func copyFileStream(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	return nil
}
