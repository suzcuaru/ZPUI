package zapret

import "testing"

// Дымовой тест нативных путей статуса (SCM/Toolhelp/registry): не паникуют
// и согласованы на машине без службы zapret.
func TestNativeServicePaths(t *testing.T) {
	state, installed := queryServiceState("zapret")
	if installed && state == 0 {
		t.Error("installed service must report a state")
	}

	_ = findProcessPID("winws.exe")

	m, _, _ := newTestManager(t)
	_ = m.GetInstalledServiceStrategy()
}
