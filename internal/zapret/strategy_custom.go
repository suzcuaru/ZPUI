package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Собственная стратегия ZPUI — композиция лучших по телеметрии механизмов
// (hostfakesplit ALT13 как база, голос Discord и игры — без cutoff).
// Живёт в папке запрета, обновления дистрибутива её сносят — восстанавливается
// тем же хуком, что и пользовательские списки (EnsureUserLists).
// Два шаблона под ядро: zapret1 (winws.exe, dpi-desync-синтаксис) и
// zapret2 (winws2.exe, lua-desync-синтаксис) — выбор по engineIsNext().
// Маркеры разные (zpui-smart / zpui-smart2), чтобы смена ядра форсировала
// перезапись файла в обе стороны (апгрейд и даунгрейд бандла).

const customStrategyFile = "general (ZPUI SMART).bat"

const customStrategyVersion = 2

const customStrategyMarker = ":: zpui-smart:v"

const customStrategyVersionNext = 6

const customStrategyMarkerNext = ":: zpui-smart2:v"

// v2: веб-секции взяты у ALT3 дословно (лидер автоподбора на Ростелекоме:
// 86 баллов / 192 Мбит/с против 35 Мбит/с у v1 с repeats=5 и multisplit) —
// лёгкий hostfakesplit ya.ru/google без повторов. Отличия от ALT3 — только
// игровые секции: TCP от ALT12 (единственная с завершающимися соединениями
// в живых замерах), UDP без cutoff (cutoff на UDP — подозреваемый срыва
// голоса/игр) и репиты 5 вместо 10.
const customStrategyContent = `@echo off
chcp 65001 > nul
:: 65001 - UTF-8
:: zpui-smart:v2 - база ALT3 (скорость) + голос/игры без cutoff

cd /d "%~dp0"
call service.bat status_zapret
call service.bat check_updates
call service.bat load_game_filter
call service.bat load_user_lists
echo:

set "BIN=%~dp0bin\"
set "LISTS=%~dp0lists\"
cd /d %BIN%

start "zapret: %~n0" /min "%BIN%winws.exe" --wf-tcp=80,443,2053,2083,2087,2096,8443,%GameFilterTCP% --wf-udp=443,19294-19344,50000-50100,%GameFilterUDP% ^
--filter-udp=443 --hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --dpi-desync=fake --dpi-desync-repeats=6 --dpi-desync-fake-quic="%BIN%quic_initial_www_google_com.bin" --new ^
--filter-udp=19294-19344,50000-50100 --filter-l7=discord,stun --dpi-desync=fake --dpi-desync-fake-discord="%BIN%ACTIVE_DISCORD_UDP.bin" --dpi-desync-fake-stun="%BIN%ACTIVE_DISCORD_UDP.bin" --dpi-desync-repeats=6 --new ^
--filter-tcp=2053,2083,2087,2096,8443 --hostlist-domains=discord.media --dpi-desync=fake,hostfakesplit --dpi-desync-fake-tls-mod=rnd,dupsid,sni=www.google.com --dpi-desync-hostfakesplit-mod=host=www.google.com,altorder=1 --dpi-desync-fooling=ts --new ^
--filter-tcp=443 --hostlist="%LISTS%list-google.txt" --ip-id=zero --dpi-desync=fake,hostfakesplit --dpi-desync-fake-tls-mod=rnd,dupsid,sni=www.google.com --dpi-desync-hostfakesplit-mod=host=www.google.com,altorder=1 --dpi-desync-fooling=ts --new ^
--filter-tcp=80,443 --hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --dpi-desync=fake,hostfakesplit --dpi-desync-fake-tls-mod=rnd,dupsid,sni=ya.ru --dpi-desync-hostfakesplit-mod=host=ya.ru,altorder=1 --dpi-desync-fooling=ts --dpi-desync-fake-http="%BIN%tls_clienthello_www_sferum_ru.bin" --new ^
--filter-udp=443 --ipset="%LISTS%ipset-all.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --dpi-desync=fake --dpi-desync-repeats=6 --dpi-desync-fake-quic="%BIN%quic_initial_www_google_com.bin" --new ^
--filter-tcp=80,443,8443 --ipset="%LISTS%ipset-all.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --dpi-desync=fake,hostfakesplit --dpi-desync-fake-tls-mod=rnd,dupsid,sni=ya.ru --dpi-desync-hostfakesplit-mod=host=ya.ru,altorder=1 --dpi-desync-fooling=ts --dpi-desync-fake-http="%BIN%tls_clienthello_www_sferum_ru.bin" --new ^
--filter-tcp=%GameFilterTCP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --dpi-desync=fake,multisplit --dpi-desync-split-pos=1,midsld --dpi-desync-fooling=badseq --dpi-desync-repeats=6 --dpi-desync-any-protocol=1 --dpi-desync-cutoff=n3 --new ^
--filter-udp=%GameFilterUDP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --dpi-desync=fake --dpi-desync-repeats=5 --dpi-desync-any-protocol=1 --dpi-desync-fake-unknown-udp="%BIN%ACTIVE_GAME_UDP.bin"
`


// customStrategyVersionOf читает маркер версии из содержимого файла;
// файл без маркера (правка пользователя) считается версией 0 — перезаписываем.
func customStrategyVersionOf(content, marker string) int {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, marker) {
			continue
		}
		rest := strings.TrimPrefix(line, marker)
		if i := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
			rest = rest[:i]
		}
		if v, err := strconv.Atoi(rest); err == nil {
			return v
		}
	}
	return 0
}

// EnsureCustomStrategy восстанавливает собственную стратегию ZPUI в папке
// запрета: обновление дистрибутива затирает её вместе со списками. Шаблон
// выбирается по установленному движку: zapret2 — генерация из конфига
// конструктора (config.SmartConfig, паспорт REM ZPUI-SMART-*), zapret1
// — статический шаблон. Файл без «своего» маркера, с устаревшей версией или с
// хешем не от текущего конфига перезаписывается (с новым паспортом и записью
// в реестр сборок smart.json, причина auto или one-shot override тюнера).
func (m *Manager) EnsureCustomStrategy() error {
	path := filepath.Join(m.cfg.GetZapretPath(), customStrategyFile)
	if engineIsNext(m.cfg) {
		rewritten, err := m.ensureSmartFile(path, m.cfg.GetSmartConfig())
		if err != nil {
			return fmt.Errorf("write %s: %w", customStrategyFile, err)
		}
		if rewritten {
			m.log.Info("zapret", "Собственная стратегия перезаписана: "+customStrategyFile)
		} else {
			m.log.Info("zapret", "Собственная стратегия актуальна: "+customStrategyFile)
		}
		return nil
	}
	if cur, err := os.ReadFile(path); err == nil {
		if customStrategyVersionOf(string(cur), customStrategyMarker) >= customStrategyVersion {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", customStrategyFile, err)
	}
	if err := os.WriteFile(path, []byte(customStrategyContent), 0644); err != nil {
		return fmt.Errorf("write %s: %w", customStrategyFile, err)
	}
	m.log.Info("zapret", "Создана собственная стратегия: "+customStrategyFile)
	return nil
}
