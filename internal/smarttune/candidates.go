package smarttune

import (
	"zpui/internal/config"
)

// Роли blob-файлов для файловых полей конфига (схема v6, R17): совпадает
// с классификацией инвентаря (zapret.smartBlobRole по имени файла).
var fileFieldRoles = map[string][]string{
	"quic_blob":    {"quic"},
	"http_blob":    {"tls"},
	"discord_blob": {"udp", "stun"},
	"game_blob":    {"udp", "stun"},
}

// Генерация кандидатов (фаза 3, R4a) и само-коррекция (волны 2+): мутации
// конфига SMART под вектор блокировок. Правила приёмов/полей/порогов —
// rules.json (компонент smarttune). Базовое правило: блок группы есть →
// включить соответствующий приём; блока нет → лишнего не тянуть.

type candidate struct {
	cfg   config.SmartConfig
	label string
}

// candidateKey — дедуп кандидатов по каноническому конфигу.
func candidateKey(c config.SmartConfig) string {
	return smartConfigKey(c)
}

// clampRepeats — границы повторов из правил.
func clampRepeats(rules *Rules, v int) int {
	if v < rules.Tuning.RepeatsMin {
		return rules.Tuning.RepeatsMin
	}
	if v > rules.Tuning.RepeatsMax {
		return rules.Tuning.RepeatsMax
	}
	return v
}

// setField — мутация конфига по имени поля из whitelist правил (та же
// поверхность, что smart_set; неизвестное поле игнорируется).
func setField(c *config.SmartConfig, field string, value interface{}) bool {
	switch field {
	case "googlevideo_recipe":
		s, ok := value.(string)
		if !ok {
			return false
		}
		c.GooglevideoRecipe = s
	case "youtube_web_recipe":
		s, ok := value.(string)
		if !ok {
			return false
		}
		c.YoutubeWebRecipe = s
	case "googlevideo_repeats":
		n, ok := value.(int)
		if !ok {
			return false
		}
		c.GooglevideoRepeats = n
	case "youtube_repeats":
		n, ok := value.(int)
		if !ok {
			return false
		}
		c.YoutubeRepeats = n
	case "blob_quic_fake":
		b, ok := value.(bool)
		if !ok {
			return false
		}
		c.BlobQuicFake = b
	case "blob_http_fake":
		b, ok := value.(bool)
		if !ok {
			return false
		}
		c.BlobHttpFake = b
	case "blob_discord_fake":
		b, ok := value.(bool)
		if !ok {
			return false
		}
		c.BlobDiscordFake = b
	case "blob_game_fake":
		b, ok := value.(bool)
		if !ok {
			return false
		}
		c.BlobGameFake = b
	case "quic_blob":
		s, ok := value.(string)
		if !ok {
			return false
		}
		c.QuicBlob = s
	case "http_blob":
		s, ok := value.(string)
		if !ok {
			return false
		}
		c.HttpBlob = s
	case "discord_blob":
		s, ok := value.(string)
		if !ok {
			return false
		}
		c.DiscordBlob = s
	case "game_blob":
		s, ok := value.(string)
		if !ok {
			return false
		}
		c.GameBlob = s
	default:
		return false
	}
	return true
}

func getField(c config.SmartConfig, field string) interface{} {
	switch field {
	case "googlevideo_recipe":
		return c.GooglevideoRecipe
	case "youtube_web_recipe":
		return c.YoutubeWebRecipe
	case "googlevideo_repeats":
		return c.GooglevideoRepeats
	case "youtube_repeats":
		return c.YoutubeRepeats
	case "blob_quic_fake":
		return c.BlobQuicFake
	case "blob_http_fake":
		return c.BlobHttpFake
	case "blob_discord_fake":
		return c.BlobDiscordFake
	case "blob_game_fake":
		return c.BlobGameFake
	case "quic_blob":
		return c.QuicBlob
	case "http_blob":
		return c.HttpBlob
	case "discord_blob":
		return c.DiscordBlob
	case "game_blob":
		return c.GameBlob
	}
	return nil
}

// techniqueEnabled — приём группы сейчас включён в конфиге.
func techniqueEnabled(rules *Rules, c config.SmartConfig, group string) bool {
	t, ok := rules.Techniques[group]
	if !ok {
		return false
	}
	if t.OnOff != "" {
		if b, ok := getField(c, t.OnOff).(bool); ok {
			return b
		}
	}
	if t.RecipeField != "" {
		s, _ := getField(c, t.RecipeField).(string)
		return s != "" && s != t.OffValue
	}
	return false
}

// techniqueOn — включить приём группы (рецепт → первый из цикла, тумблер → true).
func techniqueOn(rules *Rules, c *config.SmartConfig, group string) {
	t, ok := rules.Techniques[group]
	if !ok || len(t.Recipes) == 0 && t.OnOff == "" {
		return
	}
	if t.RecipeField != "" && len(t.Recipes) > 0 {
		setField(c, t.RecipeField, t.Recipes[0])
	}
	if t.OnOff != "" {
		setField(c, t.OnOff, true)
	}
}

// techniqueOff — выключить приём группы (рецепт → off-значение, тумблер → false).
func techniqueOff(rules *Rules, c *config.SmartConfig, group string) bool {
	t, ok := rules.Techniques[group]
	if !ok {
		return false
	}
	changed := false
	if t.RecipeField != "" && t.OffValue != "" {
		if s, _ := getField(*c, t.RecipeField).(string); s != t.OffValue {
			setField(c, t.RecipeField, t.OffValue)
			changed = true
		}
	}
	if t.OnOff != "" {
		if b, _ := getField(*c, t.OnOff).(bool); b {
			setField(c, t.OnOff, false)
			changed = true
		}
	}
	return changed
}

// recipeCycle — следующий рецепт цикла (v4 → v3 → off-значение).
func recipeCycle(rules *Rules, c config.SmartConfig, group string) (string, bool) {
	t, ok := rules.Techniques[group]
	if !ok || t.RecipeField == "" || len(t.Recipes) == 0 {
		return "", false
	}
	cur, _ := getField(c, t.RecipeField).(string)
	for i, r := range t.Recipes {
		if r == cur {
			if i+1 < len(t.Recipes) {
				return t.Recipes[i+1], true
			}
			if t.OffValue != "" {
				return t.OffValue, true
			}
			return t.Recipes[0], true
		}
	}
	return t.Recipes[0], true
}

// bumpRepeats — сдвиг повторов приёма группы на delta с клампом.
func bumpRepeats(rules *Rules, c *config.SmartConfig, group string, delta int) bool {
	t, ok := rules.Techniques[group]
	if !ok || t.Repeats == "" {
		return false
	}
	cur, _ := getField(*c, t.Repeats).(int)
	if cur == 0 {
		return false
	}
	return setField(c, t.Repeats, clampRepeats(rules, cur+delta))
}

// GenWave1 — кандидаты первой волны из стартового конфига и вектора
// блокировок (приор профиля оператора уже учтён в стартовом конфиге).
// Порядок детерминирован: combo-on (блоки), combo-lean (блоков нет —
// приёмы снять), repeats-up.
func GenWave1(rules *Rules, start config.SmartConfig, audit *Audit) []candidate {
	var out []candidate
	issues := audit.IssueGroups()
	uncertain := audit.UncertainGroups()

	comboOn := start
	changedOn := false
	for _, group := range orderedGroups(rules) {
		if issues[group] && !techniqueEnabled(rules, comboOn, group) {
			techniqueOn(rules, &comboOn, group)
			changedOn = true
		}
	}
	if changedOn {
		out = append(out, candidate{cfg: comboOn, label: "включить приёмы заблокированных групп"})
	}

	comboLean := start
	changedLean := false
	for _, group := range orderedGroups(rules) {
		if issues[group] || uncertain[group] {
			continue
		}
		if _, inferred := rules.InferGroups[group]; inferred {
			continue
		}
		if techniqueEnabled(rules, comboLean, group) && techniqueOff(rules, &comboLean, group) {
			changedLean = true
		}
	}
	if changedLean {
		out = append(out, candidate{cfg: comboLean, label: "убрать приёмы групп без блокировок"})
	}

	for _, group := range orderedGroups(rules) {
		if !issues[group] {
			continue
		}
		up := comboOn
		if bumpRepeats(rules, &up, group, rules.Tuning.RepeatsStep) {
			out = append(out, candidate{cfg: up, label: "повторы + для " + group})
		}
	}
	return out
}

// GenWave1FileAlternatives — кандидаты волны 1 с альтернативными файлами:
// блок группы есть и приём включён — предложить другой файл той же роли из
// инвентаря (схема v6, R17). Лимит попыток на волну срезает лишнее в run().
func GenWave1FileAlternatives(rules *Rules, start config.SmartConfig, audit *Audit, blobs []config.SmartBlobInfo) []candidate {
	if len(blobs) == 0 {
		return nil
	}
	var out []candidate
	for _, group := range orderedGroups(rules) {
		if !audit.Groups[group] || !techniqueEnabled(rules, start, group) {
			continue
		}
		out = append(out, fileAlternatives(rules, start, group, "", blobs)...)
	}
	return out
}

// fileAlternatives — кандидаты с альтернативными файлами поля приёма группы:
// файлы инвентаря той же роли, кроме текущего (пустого = дефолтного) значения
// и дистрибутивного дефолта. current=="" — файловая приёмка на дефолте.
func fileAlternatives(rules *Rules, cfg config.SmartConfig, group, current string, blobs []config.SmartBlobInfo) []candidate {
	t, ok := rules.Techniques[group]
	if !ok || t.FileField == "" {
		return nil
	}
	roles, ok := fileFieldRoles[t.FileField]
	if !ok {
		return nil
	}
	cur := current
	if cur == "" {
		if v, ok := getField(cfg, t.FileField).(string); ok {
			cur = v
		}
	}
	if cur == "" {
		cur = defaultBlobOf(t.FileField)
	}
	allowed := map[string]bool{}
	for _, r := range roles {
		allowed[r] = true
	}
	seen := map[string]bool{cur: true}
	var out []candidate
	for _, b := range blobs {
		if !allowed[b.Role] || seen[b.Name] {
			continue
		}
		seen[b.Name] = true
		c := cfg
		if setField(&c, t.FileField, b.Name) {
			out = append(out, candidate{cfg: c, label: "файл " + group + ": " + b.Name})
		}
	}
	return out
}

// defaultBlobOf — дистрибутивный дефолт файлового поля (исключается из
// альтернатив: если утерян, конструктор сам подберёт запасной при сборке).
func defaultBlobOf(field string) string {
	switch field {
	case "quic_blob":
		return config.SmartDefaultQuicBlob
	case "http_blob":
		return config.SmartDefaultHttpBlob
	case "discord_blob":
		return config.SmartDefaultDiscordBlob
	case "game_blob":
		return config.SmartDefaultGameBlob
	}
	return ""
}

// GenCorrection — кандидаты само-коррекции: следующая волна мутирует
// лучшего по результатам его замера («поправить свои ошибки»). Сохраняющийся
// блок группы с файловым приёмом даёт кандидатов с альтернативными файлами
// инвентаря (R17).
func GenCorrection(rules *Rules, best config.SmartConfig, audit *Audit, last *Attempt, blobs []config.SmartBlobInfo) []candidate {
	if last == nil {
		return nil
	}
	var out []candidate
	issues := audit.IssueGroups()

	// Движок вредит группе — приём группы снять (рецепт → off / тумблер → false).
	for _, group := range orderedGroups(rules) {
		if audit.HarmGroups[group] {
			c := best
			if techniqueOff(rules, &c, group) {
				out = append(out, candidate{cfg: c, label: "обход мешает " + group + " — приём снять"})
			}
		}
	}

	// Видео не едет: цикл рецептов youtube-web, затем googlevideo-повторы +.
	if last.Result != nil && last.Result.VideoChecked && !last.Result.VideoOK {
		if rc, ok := recipeCycle(rules, best, GroupYoutubeWeb); ok {
			c := best
			if setField(&c, rules.Techniques[GroupYoutubeWeb].RecipeField, rc) {
				out = append(out, candidate{cfg: c, label: "видео: рецепт youtube-web → " + rc})
			}
		}
		cg := best
		if bumpRepeats(rules, &cg, GroupGooglevideo, rules.Tuning.RepeatsStep) {
			out = append(out, candidate{cfg: cg, label: "видео: повторы googlevideo +"})
		}
	}

	// Freeze (замирание сессии): чаще виноваты большие повторы — снизить.
	if last.Result != nil && last.Result.FreezeChecked && last.Result.FreezeBlocked {
		for _, group := range []string{GroupGooglevideo, GroupYoutubeWeb} {
			c := best
			if bumpRepeats(rules, &c, group, -rules.Tuning.RepeatsStep) {
				out = append(out, candidate{cfg: c, label: "freeze: повторы " + group + " −"})
				break
			}
		}
	}

	// Группы всё ещё заблокированы: приём включить.
	for _, group := range orderedGroups(rules) {
		if !issues[group] || techniqueEnabled(rules, best, group) {
			continue
		}
		c := best
		techniqueOn(rules, &c, group)
		out = append(out, candidate{cfg: c, label: "всё ещё блок " + group + " — приём включить"})
	}

	// Блок группы сохранился при включённом файловом приёме — альтернативные
	// файлы инвентаря (R17).
	for _, group := range orderedGroups(rules) {
		if !issues[group] || !techniqueEnabled(rules, best, group) {
			continue
		}
		out = append(out, fileAlternatives(rules, best, group, "", blobs)...)
	}

	// Приёмы включены, но блоки остались: повторы +.
	if len(out) == 0 {
		for _, group := range orderedGroups(rules) {
			if !issues[group] {
				continue
			}
			c := best
			if bumpRepeats(rules, &c, group, rules.Tuning.RepeatsStep) {
				out = append(out, candidate{cfg: c, label: "блок " + group + " остался — повторы +"})
			}
		}
	}
	return out
}

// orderedGroups — детерминированный порядок групп (map в Go не упорядочен).
func orderedGroups(rules *Rules) []string {
	order := []string{
		GroupGooglevideo, GroupYoutubeWeb, GroupDiscordTCP, GroupDiscordUDP, GroupQUIC, GroupHTTP,
	}
	out := make([]string, 0, len(order))
	for _, g := range order {
		if _, ok := rules.Techniques[g]; ok {
			out = append(out, g)
		}
	}
	return out
}
