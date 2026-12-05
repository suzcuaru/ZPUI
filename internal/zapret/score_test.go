package zapret

import (
	"testing"

	"zpui/internal/blockcheck"
)

// Единая балловая формула: доступность доминирует, пинг и скорость —
// нормированные добавки; отсутствие замера оставляет его вес доступности
// (нет данных — компонента не штрафует и не награждает отдельно);
// граничные значения клампятся.
func TestScoreStrategy(t *testing.T) {
	// Идеал: все компоненты в максимуме — ровно 100.
	if got := ScoreWeighted(100, 100, 20, 50); got < 99.9 || got > 100.1 {
		t.Errorf("ideal = %v, want 100", got)
	}
	// Клампы: пинг быстрее 20 мс и скорость выше 50 Мбит/с — максимум;
	// ключевых/пинга нет — их вес в доступности, итого снова 100.
	if got := ScoreWeighted(100, -1, -50, 500); got < 99.9 || got > 100.1 {
		t.Errorf("clamped = %v, want 100", got)
	}
	// Доступность 100% без ключевых, худший пинг, без замера скорости:
	// вес ключевых+скорости (20+25) остаётся у доступности → 85.
	if got := ScoreStrategy(100, 150); got < 84.9 || got > 85.1 {
		t.Errorf("availability only = %v, want ~85", got)
	}
	// Нулевая доступность — балл ограничен пингом (<= 15).
	if got := ScoreStrategy(0, 10); got > 15.1 {
		t.Errorf("zero availability = %v, want <= 15", got)
	}
	// Порядок «худшие замеры < нет замеров < идеальные замеры»:
	// отсутствие данных между плохим и хорошим замером.
	worst := ScoreWeighted(80, -1, 150, 1)
	missing := ScoreWeighted(80, -1, 0, 0)
	perfect := ScoreWeighted(80, -1, 20, 50)
	if !(worst < missing && missing < perfect) {
		t.Errorf("missing must sit between worst and perfect: %v / %v / %v", worst, missing, perfect)
	}
	// Ранжирование: выше доступность при равных прочих — выше балл.
	if ScoreStrategy(90, 60) <= ScoreStrategy(80, 60) {
		t.Error("higher availability must win")
	}
	// Низкий пинг лучше высокого при прочих равных.
	if ScoreStrategy(80, 30) <= ScoreStrategy(80, 120) {
		t.Error("lower ping must win")
	}
	// Чем выше скорость, тем выше балл (скорость вернулась в формулу).
	if ScoreWeighted(80, -1, 60, 30) <= ScoreWeighted(80, -1, 60, 5) {
		t.Error("higher speed must win")
	}
	// Ключевые ресурсы: лучше ключевые — лучше балл.
	if ScoreWeighted(80, 100, 60, 20) <= ScoreWeighted(80, 0, 60, 20) {
		t.Error("better key availability must win")
	}
}

// WeakestComponent: худший компонент из тех, по которым есть замер;
// компоненты без данных («нет пинга/скорости») худшими не считаются.
func TestWeakestComponent(t *testing.T) {
	got := WeakestComponent(ScoreComponents{Availability: 90, KeyResources: -1, PingMs: 140, SpeedMbps: 40})
	if got != "ping" {
		t.Errorf("weakest = %q, want ping", got)
	}
	if got := WeakestComponent(ScoreComponents{Availability: 30, KeyResources: -1, PingMs: 20, SpeedMbps: 0}); got != "availability" {
		t.Errorf("weakest = %q, want availability", got)
	}
	// Нет замера скорости — «speed» не может быть худшим.
	if got := WeakestComponent(ScoreComponents{Availability: 100, KeyResources: 100, PingMs: 20, SpeedMbps: 0}); got == "speed" {
		t.Error("missing speed must not be weakest")
	}
	// Медленная скорость при идеальном остальном — худшая компонента.
	if got := WeakestComponent(ScoreComponents{Availability: 100, KeyResources: 100, PingMs: 20, SpeedMbps: 2}); got != "speed" {
		t.Errorf("weakest = %q, want speed", got)
	}
}

// Слабое звено — по той же нормировке, что балл записи: с сохранённой базой
// прямого канала пинг «равный базе» (ratio 1.0) не может быть слабым звеном
// при просевшей до 46% канала скорости.
func TestWeakestComponentWithBase(t *testing.T) {
	c := ScoreComponents{Availability: 100, KeyResources: 100, PingMs: 34, SpeedMbps: 111.9}
	// База 242 Мбит/с / 34 мс: скорость (0.46 канала) — слабое звено.
	if got := WeakestComponentN(c, 242, 34); got != "speed" {
		t.Errorf("with base: weakest = %q, want speed", got)
	}
	// Без базы — прежняя абсолютная шкала: пинг 34 мс даёт 0.86 по нормам
	// 25–90 мс против скорости 1.0 (норма 50 Мбит/с) — слабое звено пинг.
	if got := WeakestComponentN(c, 0, 0); got != "ping" {
		t.Errorf("no base: weakest = %q, want ping", got)
	}
}

func TestNormSpeedWithBase(t *testing.T) {
	// Нет базы — абсолютная шкала (50 Мбит/с = максимум).
	if got := normSpeedWithBase(50, 0); got < 0.99 {
		t.Fatalf("no base: 50 Mbps = %v, want 1", got)
	}
	// База 100: 100 Мбит/с — максимум компоненты; 90 — почти.
	if got := normSpeedWithBase(100, 100); got != 1 {
		t.Fatalf("base=100, 100 Mbps = %v, want 1", got)
	}
	if got := normSpeedWithBase(90, 100); got < 0.8 || got > 0.87 {
		t.Fatalf("base=100, 90 Mbps = %v, want ~0.83", got)
	}
	// База 100: 50 Мбит/с — половина канала, компонента ~0.17 (острая шкала).
	if got := normSpeedWithBase(50, 100); got < 0.1 || got > 0.25 {
		t.Fatalf("base=100, 50 Mbps = %v, want ~0.17", got)
	}
	// Относительность: 30 Мбит/с на канале 35 — высокий компонент,
	// на канале 300 — ноль.
	hi := normSpeedWithBase(30, 35)
	lo := normSpeedWithBase(30, 300)
	if hi < 0.7 || lo > 0.01 {
		t.Fatalf("relative speed wrong: hi=%v lo=%v", hi, lo)
	}
}

func TestScoreWeightedWithBaseOrdering(t *testing.T) {
	// На медленном канале 28 Мбит/с — почти весь канал (высокий балл),
	// на быстром 40 Мбит/с — половина (низкий), 90 — заметно лучше 40.
	slowBase := ScoreWeightedWithBase(80, -1, 60, 28, 30)
	fastA := ScoreWeightedWithBase(80, -1, 60, 40, 200)
	fastB := ScoreWeightedWithBase(80, -1, 60, 90, 200)
	if fastA >= fastB {
		t.Fatal("on a fast line 90 Mbps must outrank 40 Mbps")
	}
	if slowBase < 62 {
		t.Fatalf("28/30 Mbps must give near-full speed component, got %v", slowBase)
	}
	if !(slowBase > fastA) {
		t.Fatalf("28 Mbps on a 30-line must outrank 40 Mbps on a 200-line: %v vs %v", slowBase, fastA)
	}
}

// isKeyTarget — матч по семействам доменов основных ресурсов (приходят из
// листов запрета): точный домен, поддомен, хост из URL и голый хост из
// записей истории/телеметрии. Имя цели в листах — сама строка домена,
// поэтому матч идёт по имени-домену (имя при наличии приоритетно).
func TestIsKeyTarget(t *testing.T) {
	if !isKeyTarget("discord.com", "https://discord.com") {
		t.Fatal("discord.com must be key")
	}
	if !isKeyTarget("gateway.discord.gg", "") {
		t.Fatal("subdomain of key domain must be key (as in lists)")
	}
	if !isKeyTarget("", "https://discord.com") {
		t.Fatal("bare URL host must be matched (name-empty rows)")
	}
	if !isKeyTarget("video.googlevideo.com", "") {
		t.Fatal("bare subdomain host from history rows must be matched")
	}
	if isKeyTarget("example.com", "https://example.com") {
		t.Fatal("unrelated host must not be key")
	}
	if isKeyTarget("", "") {
		t.Fatal("empty target must not be key")
	}
}

// KeyTargetsFrom — key-подмножество целей листов: дедуп по URL-хосту
// (домен и полная URL-строка одного хоста из листа считаются один раз)
// и детерминированный порядок по хосту — счёт одинаков на одинаковых
// листах. Имя цели в листах — сама строка (домен или URL).
func TestKeyTargetsFromDedupAndOrder(t *testing.T) {
	in := []blockcheck.BulkTarget{
		{Name: "youtube.com", URL: "https://youtube.com"},
		{Name: "example.com", URL: "https://example.com"},
		{Name: "https://youtube.com", URL: "https://youtube.com"},
		{Name: "steamcommunity.com", URL: "https://steamcommunity.com"},
		{Name: "ytimg.com", URL: "https://ytimg.com"},
		{Name: "canary.discord.com", URL: "https://canary.discord.com"},
	}
	got := KeyTargetsFrom(in)
	if len(got) != 4 {
		t.Fatalf("got %d key targets, want 4 (host dedup): %+v", len(got), got)
	}
	hosts := make([]string, 0, len(got))
	for _, tg := range got {
		hosts = append(hosts, keyTargetHost(tg.Name, tg.URL))
	}
	want := []string{"canary.discord.com", "steamcommunity.com", "youtube.com", "ytimg.com"}
	for i := range want {
		if hosts[i] != want[i] {
			t.Fatalf("order = %v, want %v", hosts, want)
		}
	}
	if got[2].Name != "youtube.com" {
		t.Fatalf("dedup must keep the first occurrence per host, got %+v", got)
	}
	if len(in) != 6 || in[2].Name != "https://youtube.com" {
		t.Fatal("input slice must not be modified")
	}
}
