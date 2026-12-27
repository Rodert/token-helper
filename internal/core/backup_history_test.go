package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupHistoryMultipleVersionsAndRestore(t *testing.T) {
	e := testEngine(t)
	req := ApplyRequest{Tool: ToolClaude, BaseURL: "https://example.com", APIKey: "sk-test-1", Model: "claude-sonnet-5-5"}
	if _, err := e.Apply(req); err != nil {
		t.Fatal(err)
	}
	req.APIKey = "sk-test-2"
	req.Model = "gpt-6.2-sol"
	if _, err := e.Apply(req); err != nil {
		t.Fatal(err)
	}
	hist := e.ListBackupHistory(ToolClaude)
	if len(hist) != 2 {
		t.Fatalf("want 2 versions, got %d: %+v", len(hist), hist)
	}
	if hist[0].Operation != "reconfigure" || hist[1].Operation != "configure" {
		t.Fatalf("operations = %s,%s", hist[0].Operation, hist[1].Operation)
	}
	if hist[0].ID == hist[1].ID {
		t.Fatal("version ids must differ")
	}
	// 恢复到第一版（配置前：文件原本不存在 → 应被删除）
	if _, err := e.RestoreBackupVersion(ToolClaude, hist[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.ConfigPath(ToolClaude)); !os.IsNotExist(err) {
		t.Fatalf("config should be removed after restoring pre-config version, stat err=%v", err)
	}
	// 恢复动作本身又生成一版（before-restore-version），总数 3
	hist = e.ListBackupHistory(ToolClaude)
	if len(hist) != 3 || hist[0].Operation != "before-restore-version" {
		t.Fatalf("want 3 versions newest before-restore-version, got %+v", hist)
	}
	// 恢复第二版（第一次配置后的内容，含 sk-test-1）
	var second BackupVersion
	for _, v := range hist {
		if v.Operation == "reconfigure" {
			second = v
		}
	}
	if _, err := e.RestoreBackupVersion(ToolClaude, second.ID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(e.ConfigPath(ToolClaude))
	if err != nil || !strings.Contains(string(data), "sk-test-1") {
		t.Fatalf("restored content should contain first key: %v %s", err, data)
	}
}

func TestRestoreKeepsHistoryAndFirstSnapshot(t *testing.T) {
	e := testEngine(t)
	cfg := e.ConfigPath(ToolCodex)
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("# original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := ApplyRequest{Tool: ToolCodex, BaseURL: "https://example.com", APIKey: "sk-test", Model: "gpt-6.2-sol"}
	if _, err := e.Apply(req); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(req); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Restore(ToolCodex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(cfg)
	if string(data) != "# original\n" {
		t.Fatalf("restore original mismatch: %q", data)
	}
	// 历史保留：configure + reconfigure + restore 三版
	hist := e.ListBackupHistory(ToolCodex)
	if len(hist) != 3 {
		t.Fatalf("history must survive restore, got %d", len(hist))
	}
	if hist[0].Operation != "restore" {
		t.Fatalf("newest op = %s", hist[0].Operation)
	}
	// 非法版本 id 拒绝
	if _, err := e.RestoreBackupVersion(ToolCodex, "../manifest"); err == nil {
		t.Fatal("path traversal id must be rejected")
	}
}
