package database

import (
	"testing"

	gormlogger "gorm.io/gorm/logger"
)

// TestFormat 验证 gorm printf 风格参数的处理：
// 无参数时保留原始 msg，避免 % 被误解析；有参数时按 Sprintf 格式化。
func TestFormat(t *testing.T) {
	if got := format("100% done", nil); got != "100% done" {
		t.Fatalf("format without args = %q, want unchanged", got)
	}
	if got := format("user %d created", []interface{}{7}); got != "user 7 created" {
		t.Fatalf("format with args = %q", got)
	}
}

// TestLogModeReturnsCopy 验证 LogMode 返回新实例且不影响原实例。
func TestLogModeReturnsCopy(t *testing.T) {
	original := newZapLogger()
	changed := original.LogMode(gormlogger.Silent)

	cp, ok := changed.(*zapLogger)
	if !ok {
		t.Fatalf("LogMode returned %T, want *zapLogger", changed)
	}
	if cp == original {
		t.Fatal("LogMode returned the same instance, want a copy")
	}
	if cp.level != gormlogger.Silent {
		t.Fatalf("copy level = %v, want Silent", cp.level)
	}
	if original.level != gormlogger.Info {
		t.Fatalf("original level changed to %v, want Info", original.level)
	}
}
