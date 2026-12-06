package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Правило показа компонентных обновлений (спека component-build-updates §7,
// одобрена владельцем 05.12): компонент предлагается ТОЛЬКО если его версия
// 1) новее локальной и 2) новее вмороженной в ПОСЛЕДНИЙ ПОЛНЫЙ релиз
// приложения, установленный у пользователя. Новое приложение прячет
// компонентные предложения целиком — они приедут в его составе.

// FrozenVersionsFile — карта версий полного релиза рядом с exe
// (генерируется build.bat в dist; установщик/обновлятор сохраняют её).
const FrozenVersionsFile = "versions.json"

// FrozenVersions — версии компонентов, вмороженные в установленный полный
// релиз (versions.json из его дистрибутива). Пустые/нечислимые записи
// пропускаются; build — служебное поле. Отсутствие файла (старая установка)
// = пустая карта: компонент без вмороженной версии считается новым, и
// предложение для него разрешено.
func ReadFrozenVersions(exeDir string) map[string]string {
	data, err := os.ReadFile(filepath.Join(exeDir, FrozenVersionsFile))
	if err != nil {
		return map[string]string{}
	}
	var raw map[string]interface{}
	if json.Unmarshal(data, &raw) != nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		switch vv := v.(type) {
		case string:
			out[k] = vv
		case float64:
			out[k] = fmt.Sprintf("%g", vv)
		}
	}
	return out
}

// ComponentOfferBlockedReason — объяснение для UI, почему предложение скрыто.
func ComponentOfferBlockedReason(installed, frozen, remote string, appUpdatePending bool) string {
	if appUpdatePending {
		return "доступно новое приложение — компонент обновится в составе полного релиза"
	}
	if installed == "" {
		// Компонента нет на диске: предложение = установка комплектной
		// версии (владелец 06.12) — блокировок нет.
		return ""
	}
	if frozen != "" && !IsNewer(frozen, remote) {
		return "версия " + remote + " уже входит в полный релиз на этой машине"
	}
	return ""
}

// ComponentOfferAllowed — правило §7 целиком (включая «новое приложение»):
// предложение показывается/ставится только когда нет ни одной блокировки.
// frozen == "" — компонент не вморожен в установленный полный релиз (новый
// компонент): условие 2 считается выполненным. installed == "" — компонента
// нет на диске: предложение разрешено всегда (установка комплектной версии,
// владелец 06.12) — правило frozen защищает от ПОВТОРНЫХ предложений
// установленного, а не от установки отсутствующего.
func ComponentOfferAllowed(installed, frozen, remote string, appUpdatePending bool) bool {
	if appUpdatePending {
		return false
	}
	if installed != "" && !IsNewer(installed, remote) {
		return false
	}
	if installed == "" {
		return remote != ""
	}
	if frozen != "" && !IsNewer(frozen, remote) {
		return false
	}
	return true
}
