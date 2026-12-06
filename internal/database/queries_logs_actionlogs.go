package database

import "time"

// CleanOldActionLogs удаляет записи действий старше maxAge (ротация:
// до добавления таблица росла бесконечно — ~21 точка записи без чистки).
// Возвращает число удалённых строк.
func CleanOldActionLogs(maxAge time.Duration) (int64, error) {
	if maxAge <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-maxAge)
	res, err := DB().Exec(`DELETE FROM action_logs WHERE timestamp < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
