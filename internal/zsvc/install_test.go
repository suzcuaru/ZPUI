package zsvc

import "testing"

// Regression 07.12: ImagePath службы обязан быть в кавычках — иначе SCM
// разбирает путь по пробелам и первым делом запускает C:\Program.
func TestBinPathForSCMQuoted(t *testing.T) {
	in := `C:\Program Files\ZPUI\components\service\ZPUI-Service.exe`
	want := `"` + in + `"`
	if got := binPathForSCM(in); got != want {
		t.Fatalf("binPathForSCM = %s", got)
	}
	if binPathForSCM(want) != want {
		t.Fatal("повторная установка не должна удваивать кавычки")
	}
	// Чтение назад — без кавычек: svcUpgrade сравнивает путь с комплектом
	// и копирует файл по нему.
	if got := exePathFromSCM(want); got != in {
		t.Fatalf("exePathFromSCM = %s", got)
	}
	if got := exePathFromSCM(in); got != in {
		t.Fatalf("exePathFromSCM без кавычек = %s", got)
	}
}
