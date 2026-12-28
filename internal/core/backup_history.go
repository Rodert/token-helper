// Versioned backup history: every configure / reconfigure / localize /
// restore first snapshots the current files into a new timestamped version
// under backups/<tool>/history/<id>/, never overwriting older versions.
// The first-ever snapshot (backups/<tool>/manifest.json) is kept separately
// so "restore original" always returns to the pre-token-helper state.
package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupVersion is one traceable backup version shown in the UI.
type BackupVersion struct {
	ID        string    `json:"id"`
	Tool      ToolID    `json:"tool"`
	Operation string    `json:"operation"` // configure/reconfigure/restore/localize/delocalize/before-restore-version
	CreatedAt time.Time `json:"createdAt"`
	Files     []string  `json:"files"` // original file paths captured
}

type backupVersionManifest struct {
	BackupVersion
	Records []extraFileRecord `json:"records"`
}

func (e *Engine) historyDir(tool ToolID) string {
	return filepath.Join(e.BackupDir(), string(tool), "history")
}

// toolFiles lists every file a tool's configure/restore may touch.
func (e *Engine) toolFiles(tool ToolID) []string {
	main := e.ConfigPath(tool)
	switch tool {
	case ToolClaudeDesktop:
		mainDir, p3Dir := e.claudeDesktopDirs()
		return []string{
			main,
			filepath.Join(mainDir, "claude_desktop_config.json"),
			filepath.Join(p3Dir, "configLibrary", "_meta.json"),
			e.claudeDesktopProfilePath(),
		}
	case ToolDeepSeek:
		return []string{main, e.dshCredentialsPath()}
	case "claude-desktop-zh":
		res := e.claudeZhResourcesDir()
		files := []string{e.claudeZhConfigPath()}
		if res != "" {
			files = append(files,
				filepath.Join(res, "ion-dist", "i18n", "zh-CN.json"),
				filepath.Join(res, "ion-dist.asar"),
				claudeInfoPlistPath(res),
				filepath.Join(res, "zh-CN.json"))
		}
		if m, err := e.claudeZhManifest(); err == nil {
			for _, f := range m.Files {
				files = append(files, f.Path)
			}
		}
		return dedupePaths(files)
	default:
		if main == "" {
			return nil
		}
		return []string{main}
	}
}

func dedupePaths(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// snapshotVersion captures the current state of paths as a new backup
// version. Each call creates a fresh timestamped directory; nothing is
// overwritten, so every version stays traceable and restorable.
func (e *Engine) snapshotVersion(tool ToolID, operation string, paths []string) (*BackupVersion, error) {
	paths = dedupePaths(paths)
	if len(paths) == 0 {
		return nil, fmt.Errorf("没有可备份的文件（%s）", tool)
	}
	now := time.Now()
	base := now.Format("20060102-150405")
	dir := filepath.Join(e.historyDir(tool), base)
	for i := 1; ; i++ {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			break
		}
		dir = filepath.Join(e.historyDir(tool), fmt.Sprintf("%s-%d", base, i))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	v := BackupVersion{
		ID: filepath.Base(dir), Tool: tool, Operation: operation,
		CreatedAt: now, Files: paths,
	}
	m := backupVersionManifest{BackupVersion: v}
	for i, path := range paths {
		rec := extraFileRecord{Path: path}
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			rec.Existed = true
			rec.Backup = fmt.Sprintf("file-%d", i)
			if err := writeFileAtomic(filepath.Join(dir, rec.Backup), data, 0o600); err != nil {
				return nil, err
			}
		case os.IsNotExist(err):
		default:
			return nil, err
		}
		m.Records = append(m.Records, rec)
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, "manifest.json"), append(raw, '\n'), 0o600); err != nil {
		return nil, err
	}
	return &v, nil
}

// snapshotBeforeChange is the hook used before every mutating operation.
func (e *Engine) snapshotBeforeChange(tool ToolID, operation string) error {
	_, err := e.snapshotVersion(tool, operation, e.toolFiles(tool))
	return err
}

// ListBackupHistory returns all backup versions of a tool, newest first.
func (e *Engine) ListBackupHistory(tool ToolID) []BackupVersion {
	entries, err := os.ReadDir(e.historyDir(tool))
	if err != nil {
		return []BackupVersion{}
	}
	out := []BackupVersion{}
	for _, en := range entries {
		if !en.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(e.historyDir(tool), en.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		var m backupVersionManifest
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		out = append(out, m.BackupVersion)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// RestoreBackupVersion restores one history version. The current state is
// snapshotted first (operation before-restore-version), so restoring is
// itself traceable and reversible; no version is ever deleted here.
func (e *Engine) RestoreBackupVersion(tool ToolID, id string) (*ApplyResult, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return nil, fmt.Errorf("备份版本不合法: %s", id)
	}
	dir := filepath.Join(e.historyDir(tool), id)
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("找不到备份版本 %s（%s）", id, tool)
	}
	var m backupVersionManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("备份版本记录损坏: %w", err)
	}
	if err := e.snapshotBeforeChange(tool, "before-restore-version"); err != nil {
		return nil, fmt.Errorf("恢复前备份当前状态失败，已取消恢复: %w", err)
	}
	for _, rec := range m.Records {
		if rec.Existed {
			data, err := os.ReadFile(filepath.Join(dir, rec.Backup))
			if err != nil {
				return nil, fmt.Errorf("读取备份文件失败（%s）: %w", rec.Path, err)
			}
			if err := writeFileAtomic(rec.Path, data, 0o600); err != nil {
				return nil, err
			}
		} else if err := os.Remove(rec.Path); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return &ApplyResult{Tool: tool, BackupPath: dir,
		Message: fmt.Sprintf("已恢复到备份版本 %s（%s，恢复前状态也已另存一版）",
			id, m.CreatedAt.Format("2006-01-02 15:04:05"))}, nil
}
