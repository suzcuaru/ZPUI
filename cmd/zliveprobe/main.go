// zliveprobe — живая диагностика стратегий на реальном движке.
//
//   zliveprobe -mode probes
//       Пробы video/freeze/HTTPS под ТЕКУЩИМ движком (служба не трогается,
//       права администратора не нужны).
//
//   zliveprobe -mode switch -strategies "ALT9,ALT3,ALT6" -out results.json
//       Цикл сравнения (ТРЕБУЕТ АДМИНИСТРАТОРА): остановить службу движка →
//       для каждой стратегии запустить winws2 дочерним процессом с аргументами
//       из её .bat (тот же парсер, что у ZPUI) → пробы → убить процесс →
//       вернуть службу в исходное состояние (sc start, ImagePath не меняется).
//
// Результаты пишутся в -out (JSON) и в stdout (таблица).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"zpui/internal/zapret"
)

type probeRow struct {
	Strategy string `json:"strategy"`
	Target   string `json:"target"`
	Kind     string `json:"kind"`
	Done     bool   `json:"done"`
	OK       bool   `json:"ok"`
	Freeze   bool   `json:"freeze,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Ms       int64  `json:"ms"`
}

type report struct {
	Mode       string     `json:"mode"`
	Service    string     `json:"service"`
	Running    bool       `json:"service_was_running"`
	EngineVer  string     `json:"engine_version"`
	ArgsDump   []string   `json:"args_dump,omitempty"`
	Errors     []string   `json:"errors,omitempty"`
	Rows       []probeRow `json:"rows"`
	FinishedAt string     `json:"finished_at"`
}

func httpsGet(url string, timeout time.Duration) (done, ok bool, detail string) {
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{Proxy: nil, ResponseHeaderTimeout: timeout},
	}
	resp, err := client.Get(url)
	if err != nil {
		return false, false, err.Error()
	}
	defer resp.Body.Close()
	return true, true, fmt.Sprintf("HTTP %d", resp.StatusCode)
}

func probeSet(strategy string) []probeRow {
	const to = 8 * time.Second
	targets := []struct{ name, url string }{
		{"www.youtube.com (GET watch)", "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		{"i.ytimg.com", "https://i.ytimg.com/generate_204"},
		{"discord.com", "https://discord.com/api/v10/gateway"},
	}
	var rows []probeRow
	for _, tg := range targets {
		start := time.Now()
		done, ok, detail := httpsGet(tg.url, to)
		rows = append(rows, probeRow{Strategy: strategy, Target: tg.name, Kind: "https", Done: done, OK: ok, Detail: detail, Ms: time.Since(start).Milliseconds()})
	}
	start := time.Now()
	vr := zapret.ProbeVideo(to)
	rows = append(rows, probeRow{
		Strategy: strategy, Target: "redirector.googlevideo.com (POST /report_error)", Kind: "video",
		Done: vr.Done, OK: vr.OK,
		Detail: fmt.Sprintf("HTTP %d down=%d err=%s", vr.Status, vr.DownBytes, vr.Err),
		Ms:     time.Since(start).Milliseconds(),
	})
	start = time.Now()
	fr := zapret.ProbeFreeze(to)
	rows = append(rows, probeRow{
		Strategy: strategy, Target: "redirector.googlevideo.com (POST 18K)", Kind: "freeze",
		Done: fr.Done, OK: fr.OK, Freeze: fr.Freeze,
		Detail: fmt.Sprintf("up=%d down=%d err=%s", fr.UpBytes, fr.DownBytes, fr.Err),
		Ms:     time.Since(start).Milliseconds(),
	})
	return rows
}

func printRows(rows []probeRow) {
	for _, r := range rows {
		verdict := "OK"
		if r.Freeze {
			verdict = "FREEZE"
		} else if !r.OK {
			verdict = "FAIL"
		}
		fmt.Printf("  %-28s %-45s %-7s %5dms  %s\n", r.Strategy, r.Target, verdict, r.Ms, r.Detail)
	}
}

func indent(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := range lines {
		lines[i] = "    | " + lines[i]
	}
	return strings.Join(lines, "\n")
}

func run() int {
	mode := flag.String("mode", "probes", "probes | switch")
	zapretDir := flag.String("zapret", `C:\Program Files\ZPUI\zapret`, "папка запрета")
	strategies := flag.String("strategies", "", "стратегии для switch: ALT9,ALT3,ALT6")
	out := flag.String("out", "", "файл JSON для результатов")
	flag.Parse()

	binDir := filepath.Join(*zapretDir, "bin")
	listsDir := filepath.Join(*zapretDir, "lists")
	engine := filepath.Join(binDir, "winws2.exe")

	rep := &report{Mode: *mode, FinishedAt: time.Now().Format("2006-01-02 15:04:05")}

	// stepLog — трассировка шагов в <out>.log: живой прогон идёт в
	// отдельном консольном окне с правами админа, его stdout никто не видит.
	stepLog := func(s string) {
		fmt.Println(s)
		if *out != "" {
			f, err := os.OpenFile(*out+".log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
			if err == nil {
				fmt.Fprintf(f, "[%s] %s\n", time.Now().Format("15:04:05"), s)
				f.Close()
			}
		}
	}

	svc, svcRunning := detectService()
	rep.Service, rep.Running = svc, svcRunning
	rep.EngineVer = engineVersion(*zapretDir)
	stepLog(fmt.Sprintf("Служба: %s (running=%v), движок: %s, стратегии: %q", svc, svcRunning, rep.EngineVer, *strategies))

	switch *mode {
	case "probes":
		rep.Rows = probeSet("CURRENT")
		printRows(rep.Rows)

	case "switch":
		if !isAdmin() {
			stepLog("Нужны права администратора (остановка службы + WinDivert). Запустите от админа.")
			return 2
		}
		names := strings.Split(*strategies, ";")
		for i := range names {
			names[i] = strings.TrimSpace(names[i])
		}

		stepLog("— Базлайн под текущей службой —")
		rep.Rows = probeSet("CURRENT(service)")
		printRows(rep.Rows)

		stepLog("— Остановка службы —")
		if svcRunning {
			runSC("stop", svc)
			if !waitEngineGone(15 * time.Second) {
				rep.Errors = append(rep.Errors, "движок не умер после sc stop")
				runSC("start", svc)
				return 3
			}
		}

		for _, entry := range names {
			// Формат: "файл.bat" или "файл.bat|подстрока1,подстрока2" —
			// токены, содержащие подстроки, выбрасываются (бисект аргументов).
			name, skips := entry, ""
			if i := strings.Index(entry, "|"); i >= 0 {
				name, skips = entry[:i], entry[i+1:]
			}
			name = strings.TrimSuffix(name, ".bat") + ".bat"
			strategyPath := filepath.Join(*zapretDir, name)
			if filepath.IsAbs(name) {
				strategyPath = name
			}
			stepLog("— " + filepath.Base(name) + " —")
			tokens, err := zapret.DiagStrategyArgs(strategyPath, binDir, listsDir)
			if err != nil {
				stepLog(fmt.Sprintf("  парс не удался: %v", err))
				rep.Errors = append(rep.Errors, name+": "+err.Error())
				continue
			}
			if skips != "" {
				skipSubs := strings.Split(skips, ",")
				var kept []string
				for _, tok := range tokens {
					drop := false
					for _, s := range skipSubs {
						if s != "" && strings.Contains(tok, strings.TrimSpace(s)) {
							drop = true
							break
						}
					}
					if !drop {
						kept = append(kept, tok)
					}
				}
				stepLog(fmt.Sprintf("  бисект: убрано %d токенов (%s)", len(tokens)-len(kept), skips))
				tokens = kept
			}
			rep.ArgsDump = append(rep.ArgsDump, name+" => "+strings.Join(tokens, " "))
			stepLog(fmt.Sprintf("  аргументов: %d, старт winws2...", len(tokens)))

			var childOut strings.Builder
			cmd := exec.Command(engine, tokens...)
			cmd.Dir = binDir
			cmd.Stdout = &childOut
			cmd.Stderr = &childOut
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Start(); err != nil {
				rep.Errors = append(rep.Errors, name+" start: "+err.Error())
				continue
			}
			// Компаньон Wait: ProcessState валиден только после Wait —
			// проверяем выживание через канал, иначе проверка всегда молчит.
			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()
			alive := true
			select {
			case werr := <-waitCh:
				alive = false
				if werr != nil {
					childOut.WriteString("wait err: " + werr.Error())
				}
			case <-time.After(4 * time.Second):
			}
			if !alive {
				stepLog("  процесс умер при старте. Вывод движка:")
				stepLog(indent(childOut.String()))
				rep.Errors = append(rep.Errors, name+": процесс умер при старте")
				waitEngineGone(5 * time.Second)
				continue
			}
			rows := probeSet(strings.TrimSuffix(filepath.Base(name), ".bat"))
			rep.Rows = append(rep.Rows, rows...)
			printRows(rows)
			if childOut.Len() > 0 {
				stepLog("  вывод движка:\n" + indent(childOut.String()))
			}
			_ = cmd.Process.Kill()
			<-waitCh
			waitEngineGone(10 * time.Second)
			time.Sleep(2 * time.Second)
		}

		if svcRunning {
			stepLog("— Возврат службы —")
			runSC("start", svc)
			waitServiceRunning(svc, 20*time.Second)
		}
	}

	if *out != "" {
		if data, err := json.MarshalIndent(rep, "", "  "); err == nil {
			if err := os.WriteFile(*out, data, 0644); err != nil {
				stepLog("out file: " + err.Error())
			}
		}
	}
	rep.FinishedAt = time.Now().Format("2006-01-02 15:04:05")
	stepLog("— Готово —")
	return 0
}

func main() { os.Exit(run()) }

// ---------- утилиты ----------

func isAdmin() bool {
	_, err := os.Open(`\\.\PHYSICALDRIVE0`)
	if err == nil {
		return true
	}
	// sc stop требует админа; пробуем по-другому: открытие диска может быть
	// запрещено и админу — фолбэк наWhoami /groups.
	out, err := exec.Command("whoami", "/groups").Output()
	return err == nil && strings.Contains(strings.ToLower(string(out)), "s-1-16-12288")
}

func detectService() (string, bool) {
	for _, name := range []string{"winws2", "zapret"} {
		if serviceRunning(name) {
			return name, true
		}
	}
	return "winws2", false
}

func serviceRunning(name string) bool {
	out, err := exec.Command("sc", "query", name).CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "RUNNING") || strings.Contains(string(out), "4  RUNNING")
}

func runSC(args ...string) {
	out, _ := exec.Command("sc", args...).CombinedOutput()
	fmt.Println(strings.TrimSpace(string(out)))
}

func waitEngineGone(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out, _ := exec.Command("tasklist", "/FI", "IMAGENAME eq winws2.exe", "/NH").Output()
		if !strings.Contains(string(out), "winws2.exe") {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	exec.Command("taskkill", "/IM", "winws2.exe", "/F").Run()
	time.Sleep(time.Second)
	out, _ := exec.Command("tasklist", "/FI", "IMAGENAME eq winws2.exe", "/NH").Output()
	return !strings.Contains(string(out), "winws2.exe")
}

func waitServiceRunning(name string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if serviceRunning(name) {
			fmt.Println("Служба восстановлена: RUNNING")
			return true
		}
		time.Sleep(time.Second)
	}
	fmt.Println("Служба не поднялась за таймаут!")
	return false
}

func engineVersion(zapretDir string) string {
	data, err := os.ReadFile(filepath.Join(zapretDir, "service.bat"))
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, "LOCAL_VERSION") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				return strings.Trim(strings.TrimSpace(parts[1]), `"`)
			}
		}
	}
	return "unknown"
}
