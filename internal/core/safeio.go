// Safe file IO: atomic writes, backups and restore for tool config files.
package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// backupManifest 记录某工具配置文件在 token-helper 首次修改前的状态，
// 用于一键恢复。每个工具一份，保存在 backups/<tool>/manifest.json。
type backupManifest struct {
	Tool       ToolID    `json:"tool"`
	ConfigPath string    `json:"configPath"`
	Existed    bool      `json:"existed"`    // 修改前文件是否存在
	BackupFile string    `json:"backupFile"` // 备份文件名（相对 manifest 目录），不存在时为空
	CreatedAt  time.Time `json:"createdAt"`
}

func (e *Engine) manifestPath(tool ToolID) string {
	return filepath.Join(e.BackupDir(), string(tool), "manifest.json")
}

// ensureBackup 在首次修改某工具配置前保存原始快照。
// 已有 manifest 时不覆盖——恢复目标始终是 token-helper 接手前的原始配置。
// 返回备份文件路径（原文件不存在时返回 manifest 路径）。
func (e *Engine) ensureBackup(tool ToolID, configPath string) (string, error) {
	mp := e.manifestPath(tool)
	if _, err := os.Stat(mp); err == nil {
		return mp, nil // 已有原始快照
	}
	dir := filepath.Dir(mp)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	m := backupManifest{Tool: tool, ConfigPath: configPath, CreatedAt: time.Now()}
	data, err := os.ReadFile(configPath)
	switch {
	case err == nil:
		m.Existed = true
		m.BackupFile = "original-" + filepath.Base(configPath)
		if err := writeFileAtomic(filepath.Join(dir, m.BackupFile), data, 0o600); err != nil {
			return "", err
		}
	case os.IsNotExist(err):
		m.Existed = false
	default:
		return "", err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(mp, raw, 0o600); err != nil {
		return "", err
	}
	return mp, nil
}

// HasBackup 报告某工具是否有可恢复的原始快照。
func (e *Engine) HasBackup(tool ToolID) bool {
	_, err := os.Stat(e.manifestPath(tool))
	return err == nil
}

// Restore 把工具配置恢复到 token-helper 首次修改前的状态，并清除首次
// 快照（备份历史版本保留，可追溯）。恢复前当前状态另存一个版本。
func (e *Engine) Restore(tool ToolID) (*ApplyResult, error) {
	if err := e.snapshotBeforeChange(tool, "restore"); err != nil {
		return nil, fmt.Errorf("恢复前备份当前状态失败，已取消恢复: %w", err)
	}
	mp := e.manifestPath(tool)
	raw, err := os.ReadFile(mp)
	if err != nil {
		return nil, fmt.Errorf("没有可恢复的备份（%s 尚未被 token-helper 修改过）", tool)
	}
	var m backupManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("备份记录损坏: %w", err)
	}
	if m.Existed {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(mp), m.BackupFile))
		if err != nil {
			return nil, fmt.Errorf("读取备份文件失败: %w", err)
		}
		if err := writeFileAtomic(m.ConfigPath, data, 0o600); err != nil {
			return nil, err
		}
	} else {
		// 原本不存在：删除 token-helper 创建的文件即恢复原状。
		if err := os.Remove(m.ConfigPath); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	if tool == ToolCursor {
		// 桌面版三件套摘要一并删除（主配置已按快照恢复）。
		_ = os.Remove(filepath.Join(e.AppDir, "cursor_config.json"))
	}
	if tool == ToolDeepSeek {
		// 密钥文件（.credentials.yaml）一并恢复到首次修改前。
		e.restoreExtraBackup(tool, e.dshCredentialsPath())
	}
	// 多附加文件（Claude 桌面 3P profile 等）逐字恢复。
	e.restoreExtraFiles(tool)
	// 清除首次快照，下次配置重新记录；history/ 备份版本保留不删。
	dir := filepath.Dir(mp)
	_ = os.Remove(mp)
	if m.BackupFile != "" {
		_ = os.Remove(filepath.Join(dir, m.BackupFile))
	}
	_ = os.Remove(e.extraFilesManifestPath(tool))
	if entries, err := os.ReadDir(dir); err == nil {
		for _, en := range entries {
			if len(en.Name()) > 6 && en.Name()[:6] == "extra-" {
				_ = os.Remove(filepath.Join(dir, en.Name()))
			}
		}
	}
	return &ApplyResult{Tool: tool, ConfigPath: m.ConfigPath, Message: "已恢复到 token-helper 修改前的原始配置"}, nil
}

// writeFileAtomic 以临时文件 + rename 的方式原子写入，避免中断损坏配置。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".token-helper-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后此 Remove 无副作用
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// readJSONMap 读取 JSON 对象文件；文件不存在或为空返回空 map。
// UseNumber 避免大整数被 float64 改写。
func readJSONMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("解析 %s 失败（原文件未改动）: %w", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func marshalJSON(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// extraFileRecord 多附加文件快照记录。
type extraFileRecord struct {
	Path    string `json:"path"`
	Existed bool   `json:"existed"`
	Backup  string `json:"backup,omitempty"`
}

func (e *Engine) extraFilesManifestPath(tool ToolID) string {
	return filepath.Join(e.BackupDir(), string(tool), "extra-files.json")
}

// ensureExtraFilesBackup 首次修改多个附加文件前逐个快照；已有记录不覆盖。
func (e *Engine) ensureExtraFilesBackup(tool ToolID, paths []string) error {
	mp := e.extraFilesManifestPath(tool)
	if _, err := os.Stat(mp); err == nil {
		return nil
	}
	dir := filepath.Dir(mp)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var records []extraFileRecord
	for i, path := range paths {
		rec := extraFileRecord{Path: path}
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			rec.Existed = true
			rec.Backup = fmt.Sprintf("extra-%d", i)
			if err := writeFileAtomic(filepath.Join(dir, rec.Backup), data, 0o600); err != nil {
				return err
			}
		case os.IsNotExist(err):
		default:
			return err
		}
		records = append(records, rec)
	}
	raw, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(mp, append(raw, '\n'), 0o600)
}

// restoreExtraFiles 逐字恢复多附加文件（原本不存在的删除）。
func (e *Engine) restoreExtraFiles(tool ToolID) {
	mp := e.extraFilesManifestPath(tool)
	raw, err := os.ReadFile(mp)
	if err != nil {
		return
	}
	var records []extraFileRecord
	if json.Unmarshal(raw, &records) != nil {
		return
	}
	for _, rec := range records {
		if rec.Existed {
			data, err := os.ReadFile(filepath.Join(filepath.Dir(mp), rec.Backup))
			if err == nil {
				_ = writeFileAtomic(rec.Path, data, 0o600)
			}
		} else {
			_ = os.Remove(rec.Path)
		}
	}
}
