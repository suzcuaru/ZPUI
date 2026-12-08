//go:build windows

package traybridge

import (
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// permissivePipeACL — боевой DACL (SYSTEM + администраторы) из неэлевированного
// тест-процесса не открывается: владельцу трубы доступ даём независимо от повышения.
func permissivePipeACL(t *testing.T) {
	t.Helper()
	old := pipeSDDL
	pipeSDDL = "D:P(A;;GA;;;OW)(A;;GA;;;SY)(A;;GA;;;BA)"
	t.Cleanup(func() { pipeSDDL = old })
}

func testPipeName(tag string) string {
	return `\\.\pipe\zpui-traybridge-test-` + tag + `-` +
		strconv.Itoa(os.Getpid()) + `-` + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// startTestServer — сервер и ожидание готовности акцептора.
func startTestServer(t *testing.T, handler func([]byte) []byte) string {
	t.Helper()
	name := testPipeName("srv")
	srv := NewServer(name, handler, nil)
	go srv.Run()
	t.Cleanup(srv.Stop)
	return name
}

func waitPipeCall(t *testing.T, name string, req []byte) ([]byte, error) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, err := Call(name, req, 2*time.Second)
		if err == nil || time.Now().After(deadline) {
			return raw, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPipeRoundtrip(t *testing.T) {
	permissivePipeACL(t)
	name := startTestServer(t, func(line []byte) []byte {
		return HandleBridgeLine(inMemoryDispatch, line)
	})

	raw, err := waitPipeCall(t, name, StateRequest())
	if err != nil {
		t.Fatalf("get_state: %v", err)
	}
	if m := respMap(t, raw); m["status"] != "ok" {
		t.Fatalf("get_state shape: %v", m)
	}

	raw, err = Call(name, ActionRequest("dns", "on"), 2*time.Second)
	if err != nil {
		t.Fatalf("action: %v", err)
	}
	if m := respMap(t, raw); m["acted"] != "dns" {
		t.Fatalf("action shape: %v", m)
	}
}

func TestCallMissingPipeIsOfflineFast(t *testing.T) {
	start := time.Now()
	_, err := Call(testPipeName("missing"), StateRequest(), 3*time.Second)
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("нет трубы — ожидался ErrOffline, got %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("офлайн должен наступать сразу, заняло %s", took)
	}
}

// Параллельные roundtrip: между подключением клиента и созданием следующего
// экземпляра труба мгновение «занята» — ретрей openPipe не даёт ей стать
// ложным офлайном (фронт после одной ошибки GetState показывает офлайн-вид).
func TestPipeConcurrentCallsNoFalseOffline(t *testing.T) {
	permissivePipeACL(t)
	name := startTestServer(t, func(line []byte) []byte {
		return HandleBridgeLine(inMemoryDispatch, line)
	})
	if _, err := waitPipeCall(t, name, StateRequest()); err != nil {
		t.Fatalf("warmup: %v", err)
	}

	// Объём — по чувствительности: гонка закрывания хендла (07.12: разрыв
	// шёл после CloseHandle и доставался чужому соединению) на 96 вызовах
	// ловилась лишь в ~15% прогонов.
	const workers, callsEach = 16, 60
	var wg sync.WaitGroup
	errs := make(chan error, workers*callsEach)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < callsEach; j++ {
				if _, err := Call(name, StateRequest(), 3*time.Second); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("параллельный вызов упал: %v", err)
	}
}

// Медленный обработчик (переустановка службы) — НЕ офлайн: труба есть,
// ответ просто не успел.
func TestCallSlowHandlerIsNotOffline(t *testing.T) {
	permissivePipeACL(t)
	name := startTestServer(t, func([]byte) []byte {
		time.Sleep(250 * time.Millisecond)
		return []byte(`{"status":"ok"}`)
	})
	if _, err := waitPipeCall(t, name, StateRequest()); err != nil {
		t.Fatalf("warmup: %v", err)
	}

	_, err := Call(name, StateRequest(), 50*time.Millisecond)
	if err == nil {
		t.Fatal("ожидался таймаут")
	}
	if errors.Is(err, ErrOffline) {
		t.Fatalf("медленный ответ посчитан офлайном: %v", err)
	}
	if _, err := Call(name, StateRequest(), 3*time.Second); err != nil {
		t.Fatalf("с достаточным сроком ответа нет: %v", err)
	}
}

func TestServerStopMakesPipeOffline(t *testing.T) {
	permissivePipeACL(t)
	name := testPipeName("stop")
	srv := NewServer(name, func(line []byte) []byte { return line }, nil)
	go srv.Run()
	if _, err := waitPipeCall(t, name, []byte(`{"method":"get_state"}`)); err != nil {
		t.Fatalf("before stop: %v", err)
	}
	srv.Stop()

	_, err := Call(name, StateRequest(), 2*time.Second)
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("после Stop ожидался ErrOffline, got %v", err)
	}
}
