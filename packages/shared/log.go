package shared

import (
	"encoding/json"
	"fmt"
	"time"
)

// ログのレベル。
const (
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"
)

// Log は 1 イベント 1 行の構造化 JSON ログを標準出力へ出力する。
//
// wrangler tail や Workers Logs で機械的に解析できるよう、
// 1 件のログを 1 行の JSON にまとめる。
func Log(level string, worker string, message string, fields map[string]any) {
	entry := map[string]any{
		"level":   level,
		"worker":  worker,
		"message": message,
		"time":    time.Now().UTC().Format(time.RFC3339),
	}
	for key, value := range fields {
		entry[key] = value
	}
	data, err := json.Marshal(entry)
	if err != nil {
		// シリアライズできない場合は最低限の情報だけを平面で出力する。
		fmt.Printf("{\"level\":%q,\"worker\":%q,\"message\":%q,\"log_error\":%q}\n",
			level, worker, message, err.Error())
		return
	}
	fmt.Println(string(data))
}
