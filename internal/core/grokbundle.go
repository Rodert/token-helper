// Grok Build desktop routing strategies: bundle patch + launch flags.
package core

// 导向机制（多策略，按客户端版本探测；只参考公开行为，不抄代码）：
//
// 真机实测（2026-12-27，Cursor 3.36.4）：只改 state.vscdb 的
// storedServerBackendUrl 会被客户端本地拦截（「已切换到其他服务器」
// 锁窗口、零网络请求）。公开资料显示现行可用组合是：
//  1. 修补安装目录 resources/app 内 workbench JS 中的后端地址为
//     本地桥，并同步 product.json 校验和（AI-Helper 公开教程行为）；
//  2. 同步 state.vscdb 后端键 + 本地账号令牌/会员键组合（grokstate.go）；
//  3. 用户 settings.json 关闭 HTTP/2、开启代理支持（同上教程行为）；
//  4. ≤3.33 另可用启动参数 --test-backend-url + 环境变量
//     MOLTEN_GLASS_BACKEND_URL（3.32 起 renderer 可能收不到、
//     3.34+ release 明确忽略，仅作旧版辅助策略）；
//  5. 3.34+ 私有推理路径：写 private-inference TOML 指向本地桥
//     /v1（responses），启动时以 CURSOR_PRIVATE_INFERENCE_CONFIG
//     传入；3.35+ 有服务端 AdmitRun 权益校验，未必放行，如实提示。
//
// 全部修补先备份、可一键逐字还原；客户端更新覆盖修补后状态回到
// 官方直连，重新一键配置即可。无法确认绕过时界面如实提示，
// 不宣称可用（见 GrokDesktopStatus 与卡片小字）。

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	grokOfficialBackend = "https://api2.cursor.sh"
)

func grokLocalBackend(port int) string {
	if port <= 0 {
		port = DefaultBridgePort
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

// grokWorkbenchFiles 需要修补的 workbench 文件（相对 resources/app）。
var grokWorkbenchFiles = []string{
	"out/vs/workbench/workbench.desktop.main.js",
	"out/vs/workbench/workbench.glass.main.js",
}

// grokAppDirCandidates 安装目录 resources/app 候选（新旧名都查）。
func grokAppDirCandidates(home, goos string) []string {
	switch goos {
	case "darwin":
		return []string{
			"/Applications/Grok Build.app/Contents/Resources/app",
			"/Applications/Cursor.app/Contents/Resources/app",
			filepath.Join(home, "Applications", "Grok Build.app", "Contents", "Resources", "app"),
			filepath.Join(home, "Applications", "Cursor.app", "Contents", "Resources", "app"),
		}
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		return []string{
			filepath.Join(local, "Programs", "Grok Build", "resources", "app"),
			filepath.Join(local, "Programs", "Cursor", "resources", "app"),
			filepath.Join(local, "Programs", "cursor", "resources", "app"),
		}
	default:
		return []string{
			"/usr/share/cursor/resources/app",
			"/opt/Cursor/resources/app",
			filepath.Join(home, ".local", "share", "cursor", "resources", "app"),
		}
	}
}

func (e *Engine) grokAppDir() (string, error) {
	if e.GrokAppDir != "" {
		if _, err := os.Stat(filepath.Join(e.GrokAppDir, "product.json")); err == nil {
			return e.GrokAppDir, nil
		}
		return "", ErrGrokDesktopNotFound
	}
	for _, d := range grokAppDirCandidates(e.HomeDir, runtime.GOOS) {
		if _, err := os.Stat(filepath.Join(d, "product.json")); err == nil {
			return d, nil
		}
	}
	return "", ErrGrokDesktopNotFound
}

// grokClientVersion 从 product.json 读客户端版本（探测失败返回空）。
func grokClientVersion(appDir string) string {
	data, err := os.ReadFile(filepath.Join(appDir, "product.json"))
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	v, _ := m["version"].(string)
	return v
}

// grokStrategy 按版本选导向策略说明（界面如实提示用）。
func grokStrategy(version string) string {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return "bundle-patch+state-keys"
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return "bundle-patch+state-keys"
	}
	switch {
	case minor <= 31:
		return "launch-flag+bundle-patch+state-keys"
	case minor <= 33:
		return "bundle-patch+state-keys（启动参数在 3.32+ 可能失效）"
	default:
		return "bundle-patch+state-keys+private-inference（3.34+ 启动参数已被忽略）"
	}
}

// vscodeChecksum product.json checksums 的算法：SHA-256 后 base64 去填充。
func vscodeChecksum(data []byte) string {
	sum := sha256.Sum256(data)
	return strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
}

type grokBundleFile struct {
	Rel      string `json:"rel"`
	Backup   string `json:"backup"`
	SHA256   string `json:"sha256"`
	Replaced int    `json:"replaced"`
}

type grokBundleManifest struct {
	AppDir    string           `json:"appDir"`
	Version   string           `json:"version"`
	CreatedAt time.Time        `json:"createdAt"`
	Files     []grokBundleFile `json:"files"`
}

func (e *Engine) grokBundleManifestPath() string {
	return filepath.Join(e.BackupDir(), "grok-build", "bundle-manifest.json")
}

func sha256Hex(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// patchGrokBundle 修补 workbench JS 后端地址 + product.json 校验和。
// 先备份原文件（同版本已有备份不覆盖）；找不到官方地址且未修补时
// 报错（版本不兼容），不写坏文件；已修补但无备份时拒绝（无法还原）。
func (e *Engine) patchGrokBundle(port int) error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return err
	}
	local := grokLocalBackend(port)
	manifestPath := e.grokBundleManifestPath()
	backupDir := filepath.Join(e.BackupDir(), "grok-build", "bundle")
	version := grokClientVersion(appDir)

	var existing *grokBundleManifest
	if raw, err := os.ReadFile(manifestPath); err == nil {
		var m grokBundleManifest
		if json.Unmarshal(raw, &m) == nil {
			existing = &m
		}
	}

	type pending struct {
		rel      string
		path     string
		original []byte
		patched  []byte
		replaced int
	}
	var pend []pending
	patchedAlready := false
	for _, rel := range grokWorkbenchFiles {
		path := filepath.Join(appDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			continue // glass 文件旧版不存在，跳过
		}
		if bytes.Contains(data, []byte(local)) && !bytes.Contains(data, []byte(grokOfficialBackend)) {
			patchedAlready = true
			continue
		}
		n := bytes.Count(data, []byte(grokOfficialBackend))
		if n == 0 {
			continue
		}
		pend = append(pend, pending{rel, path, data,
			bytes.ReplaceAll(data, []byte(grokOfficialBackend), []byte(local)), n})
	}
	if len(pend) == 0 {
		if patchedAlready {
			if existing == nil {
				return fmt.Errorf("Grok Build 客户端文件已被修补但缺少原始备份，拒绝继续；请重装 Grok Build 或先恢复官方连接")
			}
			return nil // 已修补且有备份，幂等
		}
		return fmt.Errorf("在 Grok Build 客户端文件中未找到官方后端地址（版本 %s 可能不兼容），未改动任何文件；终端版配置仍可用", version)
	}
	// 客户端已更新（版本变化）且文件是官方原样：旧备份作废，重新备份。
	if existing != nil && existing.Version != version {
		existing = nil
		_ = os.RemoveAll(backupDir)
		_ = os.Remove(manifestPath)
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return err
	}
	manifest := grokBundleManifest{AppDir: appDir, Version: version, CreatedAt: time.Now()}
	if existing != nil {
		manifest = *existing
	}
	known := map[string]bool{}
	for _, f := range manifest.Files {
		known[f.Rel] = true
	}
	// 先备份全部原文件（含 product.json），再逐个写入；失败回滚已写文件。
	productPath := filepath.Join(appDir, "product.json")
	productOrig, err := os.ReadFile(productPath)
	if err != nil {
		return err
	}
	all := append([]pending{}, pend...)
	all = append(all, pending{"product.json", productPath, productOrig, nil, 0})
	for _, p := range all {
		if known[p.rel] {
			continue
		}
		backupName := strings.ReplaceAll(p.rel, "/", "__")
		if err := writeFileAtomic(filepath.Join(backupDir, backupName), p.original, 0o600); err != nil {
			return fmt.Errorf("备份 Grok Build 客户端文件失败，已取消修补: %w", err)
		}
		manifest.Files = append(manifest.Files, grokBundleFile{
			Rel: p.rel, Backup: backupName, SHA256: sha256Hex(p.original), Replaced: p.replaced,
		})
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(manifestPath, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	rollback := func(err error) error {
		_ = e.restoreGrokBundle()
		return err
	}
	for _, p := range pend {
		if err := writeFileAtomic(p.path, p.patched, 0o644); err != nil {
			return rollback(fmt.Errorf("修补 Grok Build 客户端文件 %s 失败，已回滚: %w", p.rel, err))
		}
	}
	// 同步 product.json 中对应文件的校验和（键为相对 out/ 的路径）。
	var product map[string]any
	dec := json.NewDecoder(bytes.NewReader(productOrig))
	dec.UseNumber()
	if err := dec.Decode(&product); err == nil {
		if sums, ok := product["checksums"].(map[string]any); ok {
			changed := false
			for _, p := range pend {
				key := strings.TrimPrefix(p.rel, "out/")
				if _, ok := sums[key]; ok {
					sums[key] = vscodeChecksum(p.patched)
					changed = true
				}
			}
			if changed {
				data, err := marshalJSON(product)
				if err != nil {
					return rollback(err)
				}
				if err := writeFileAtomic(productPath, data, 0o644); err != nil {
					return rollback(fmt.Errorf("更新 Grok Build product.json 校验和失败，已回滚: %w", err))
				}
			}
		}
	}
	return nil
}

// restoreGrokBundle 从备份逐字还原客户端文件；无备份时对可识别的
// 本地地址做反向替换兜底。
func (e *Engine) restoreGrokBundle() error {
	manifestPath := e.grokBundleManifestPath()
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return e.reverseGrokBundlePatch()
		}
		return err
	}
	var manifest grokBundleManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("Grok Build 客户端备份记录损坏，未改动: %w", err)
	}
	backupDir := filepath.Join(e.BackupDir(), "grok-build", "bundle")
	for _, f := range manifest.Files {
		data, err := os.ReadFile(filepath.Join(backupDir, f.Backup))
		if err != nil {
			return fmt.Errorf("读取 Grok Build 备份 %s 失败，未还原: %w", f.Rel, err)
		}
		if sha256Hex(data) != f.SHA256 {
			return fmt.Errorf("Grok Build 备份 %s 校验不一致，未还原", f.Rel)
		}
		target := filepath.Join(manifest.AppDir, filepath.FromSlash(f.Rel))
		if err := writeFileAtomic(target, data, 0o644); err != nil {
			return fmt.Errorf("还原 Grok Build 文件 %s 失败: %w", f.Rel, err)
		}
	}
	_ = os.RemoveAll(backupDir)
	_ = os.Remove(manifestPath)
	return nil
}

func (e *Engine) reverseGrokBundlePatch() error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return nil // 未安装桌面版，无需还原
	}
	local := grokLocalBackend(DefaultBridgePort)
	for _, rel := range grokWorkbenchFiles {
		path := filepath.Join(appDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(data, []byte(local)) {
			continue
		}
		restored := bytes.ReplaceAll(data, []byte(local), []byte(grokOfficialBackend))
		if err := writeFileAtomic(path, restored, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ---- 用户 settings.json（disableHttp2 / proxySupport）----

type grokSettingsSnapshot struct {
	Path   string         `json:"path"`
	Values map[string]any `json:"values"` // nil 值表示键原本不存在
}

func (e *Engine) grokSettingsSnapshotPath() string {
	return filepath.Join(e.BackupDir(), "grok-build", "settings-snapshot.json")
}

// grokUserSettingsPath 由 state.vscdb 路径推导 User/settings.json。
func grokUserSettingsPath(dbPath string) string {
	// .../User/globalStorage/state.vscdb -> .../User/settings.json
	return filepath.Join(filepath.Dir(filepath.Dir(dbPath)), "settings.json")
}

var grokSettingsPatch = map[string]any{
	"cursor.general.disableHttp2": true,
	"http.proxySupport":           "on",
}

func (e *Engine) patchGrokUserSettings(dbPath string) error {
	path := grokUserSettingsPath(dbPath)
	m, err := readJSONMap(path)
	if err != nil {
		return nil // settings.json 是 JSONC/损坏时不硬改，跳过此策略
	}
	snapPath := e.grokSettingsSnapshotPath()
	if _, err := os.Stat(snapPath); os.IsNotExist(err) {
		snap := grokSettingsSnapshot{Path: path, Values: map[string]any{}}
		for k := range grokSettingsPatch {
			snap.Values[k] = m[k] // 不存在时为 nil
		}
		raw, err := json.MarshalIndent(snap, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFileAtomic(snapPath, append(raw, '\n'), 0o600); err != nil {
			return err
		}
	}
	for k, v := range grokSettingsPatch {
		m[k] = v
	}
	data, err := marshalJSON(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0o600)
}

func (e *Engine) restoreGrokUserSettings() error {
	snapPath := e.grokSettingsSnapshotPath()
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		return nil
	}
	var snap grokSettingsSnapshot
	if json.Unmarshal(raw, &snap) != nil {
		return nil
	}
	m, err := readJSONMap(snap.Path)
	if err != nil {
		return nil
	}
	for k, v := range snap.Values {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	data, err := marshalJSON(m)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(snap.Path, data, 0o600); err != nil {
		return err
	}
	_ = os.Remove(snapPath)
	return nil
}

// ---- 私有推理 TOML（3.34+ 辅助策略）----

func (e *Engine) grokPrivateInferencePath() string {
	return filepath.Join(e.AppDir, "grok-build-private-inference.toml")
}

func (e *Engine) writeGrokPrivateInference(port int, model string) error {
	if model == "" {
		model = "token-helper"
	}
	content := "# Generated by token-helper: Grok Build private-inference -> local bridge.\n" +
		"[model_providers.token-helper]\n" +
		"base_url = " + tomlQuote(grokLocalBackend(port)+"/v1") + "\n" +
		"api_backend = \"responses\"\n" +
		"env_key = \"CURSOR_LOCAL_AGENT_API_KEY\"\n" +
		"show_listed_models = true\n\n" +
		"[models]\ndefault = " + tomlQuote(model) + "\n\n" +
		"[model." + tomlQuote(model) + "]\n" +
		"model = " + tomlQuote(model) + "\n" +
		"model_provider = \"token-helper\"\n"
	return writeFileAtomic(e.grokPrivateInferencePath(), []byte(content), 0o600)
}

// ---- 桌面状态（拦截检测与如实提示）----

// GrokDesktopStatus 桌面版导向状态：是否已修补、版本、策略、桥是否
// 收到过客户端请求。客户端本地拦截（「已切换到其他服务器」）无法
// 程序化检测：patched=true 但桥长时间零请求时界面提示先退出客户端
// 再点「恢复原样」。
type GrokDesktopStatus struct {
	Installed     bool   `json:"installed"`
	Version       string `json:"version"`
	Strategy      string `json:"strategy"`
	Patched       bool   `json:"patched"`
	Backend       string `json:"backend"`
	LastRequestAt string `json:"lastRequestAt"`
	Message       string `json:"message"`
}

func (e *Engine) GrokDesktopStatus() GrokDesktopStatus {
	st := GrokDesktopStatus{}
	if appDir, err := e.grokAppDir(); err == nil {
		st.Installed = true
		st.Version = grokClientVersion(appDir)
	}
	st.Strategy = grokStrategy(st.Version)
	if _, err := os.Stat(e.grokBundleManifestPath()); err == nil {
		st.Patched = true
	}
	if dbPath, err := e.grokStateDBPath(); err == nil {
		st.Installed = true
		if db, err := openGrokStateDB(dbPath); err == nil {
			defer db.Close()
			var v []byte
			if err := db.QueryRow(`SELECT value FROM ItemTable WHERE key=?`,
				"cursorAuth/storedServerBackendUrl").Scan(&v); err == nil {
				st.Backend = string(v)
				if strings.HasPrefix(st.Backend, "http://127.0.0.1:") {
					st.Patched = true
				}
			}
		}
	}
	if e.bridge != nil {
		if t := e.bridge.lastRequestAt(); !t.IsZero() {
			st.LastRequestAt = t.Format(time.RFC3339)
		}
	}
	switch {
	case !st.Installed:
		st.Message = "未检测到 Grok Build 桌面版，终端版配置不受影响"
	case st.Patched && st.LastRequestAt == "":
		st.Message = "已修补指向本地桥；重启 Grok Build 后选模型对话。若出现「已切换到其他服务器」拦截，请完全退出 Grok Build 后点「恢复原样」回到官方，再重新一键配置"
	case st.Patched:
		st.Message = "已接入本地桥（桥已收到客户端请求）"
	default:
		st.Message = "桌面版为官方直连；一键配置将修补指向本地桥（先备份，可恢复原样）"
	}
	return st
}

// ---- 启动客户端（旧版启动参数策略）----

// grokLaunchCommand 构造启动命令：≤3.33 带 --test-backend-url 与
// MOLTEN_GLASS_BACKEND_URL；3.34+ 参数被忽略，只带私有推理环境。
func grokLaunchCommand(goos, appDir string, port int, token, privateInferencePath, version string) (string, []string, []string) {
	local := grokLocalBackend(port)
	env := []string{
		"MOLTEN_GLASS_BACKEND_URL=" + local,
		"CURSOR_LOCAL_AGENT_BASE_URL=" + local + "/v1",
		"CURSOR_LOCAL_AGENT_API_KEY=" + token,
	}
	if privateInferencePath != "" {
		env = append(env, "CURSOR_PRIVATE_INFERENCE_CONFIG="+privateInferencePath)
	}
	var args []string
	parts := strings.Split(version, ".")
	if len(parts) >= 2 {
		if minor, err := strconv.Atoi(parts[1]); err == nil && minor <= 33 {
			args = append(args, "--test-backend-url", local)
		}
	}
	switch goos {
	case "darwin":
		// appDir = .../Contents/Resources/app -> .../Contents/MacOS/<bin>
		macOS := filepath.Join(filepath.Dir(filepath.Dir(appDir)), "MacOS")
		for _, name := range []string{"Cursor", "Grok Build"} {
			p := filepath.Join(macOS, name)
			if _, err := os.Stat(p); err == nil {
				return p, args, env
			}
		}
		return filepath.Join(macOS, "Cursor"), args, env
	case "windows":
		root := filepath.Dir(filepath.Dir(appDir)) // resources/app -> 安装根
		for _, name := range []string{"Cursor.exe", "Grok Build.exe"} {
			p := filepath.Join(root, name)
			if _, err := os.Stat(p); err == nil {
				return p, args, env
			}
		}
		return filepath.Join(root, "Cursor.exe"), args, env
	default:
		return "cursor", args, env
	}
}

// LaunchGrokBuild 以本地桥导向启动桌面客户端（桥需已启动）。
func (e *Engine) LaunchGrokBuild() error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return err
	}
	s, _ := e.LoadSettings()
	name, args, env := grokLaunchCommand(runtime.GOOS, appDir, DefaultBridgePort,
		s.BridgeToken, e.grokPrivateInferencePath(), grokClientVersion(appDir))
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	return cmd.Start()
}

var _ = errors.Is
