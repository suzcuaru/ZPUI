package database

import (
	"time"
)

// SmartTuneSample — обучающий сэмпл авто-тюнера SMART (спека 2026-12-06,
// R4c): одна запись на каждую попытку (кандидат волны). Конфиг и аудит —
// JSON-тексты; выгрузка на сервер — отдельная задача ZPUI-Server (Ф4).
// Operator+ASN — per-ASN канон (уточнение владельца 06.12): одна сеть под
// разными geo-IP именами — один оператор обучения.
type SmartTuneSample struct {
	ID          int64
	TS          time.Time
	Operator    string
	ASN         string
	ConfigHash  string
	Config      string
	Audit       string
	ScoreBefore float64
	ScoreAfter  float64
	Tests       string
	Wave        int
	Outcome     string
}

// SaveSmartTuneSample пишет сэмпл попытки тюнера.
func SaveSmartTuneSample(s *SmartTuneSample) error {
	if s.TS.IsZero() {
		s.TS = time.Now()
	}
	_, err := DB().Exec(`
		INSERT INTO smart_tune_samples (ts, operator, asn, config_hash, config, audit, score_before, score_after, tests, wave, outcome)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, s.TS, s.Operator, s.ASN, s.ConfigHash, s.Config, s.Audit, s.ScoreBefore, s.ScoreAfter, s.Tests, s.Wave, s.Outcome)
	return err
}

// SmartTuneSamplesCount — всего сэмплов тюнера (диагностика/телеметрия).
func SmartTuneSamplesCount() (int64, error) {
	var n int64
	err := DB().QueryRow(`SELECT COUNT(*) FROM smart_tune_samples`).Scan(&n)
	return n, err
}

// SmartTuneSamplesByOperator — число сэмплов по per-ASN канону оператора.
// «Тюнер уже обучался на этой сети» решается профилем-файлом, счётчик —
// для диагностики.
func SmartTuneSamplesByOperator(operator string) (int64, error) {
	var n int64
	err := DB().QueryRow(`SELECT COUNT(*) FROM smart_tune_samples WHERE operator = ?`, operator).Scan(&n)
	return n, err
}
