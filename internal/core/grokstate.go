// Grok Build desktop state.vscdb patch/restore (target keys only).
package core

// 修补 Grok Build（原 Cursor）桌面客户端本地状态 state.vscdb：
// 只动目标键、事务写入、只快照目标键原值（绝不整库拷贝，库可达
// 数 GB）、失败回滚、「恢复原样」逐字还原（含缺失键删除、blob 原样）。
//
// sqlite 驱动选 modernc.org/sqlite：纯 Go 无 CGO，三平台交叉编译
// （含 macOS universal）不用改 CI 工具链；代价是二进制体积增加
// （约 +10MB 量级，见 develop.md 实测）。不调用系统 sqlite3：
// Windows 无自带 sqlite3，兜底路径不可靠。

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrGrokDesktopNotFound 桌面版状态库不存在（未安装或路径变化）。
var ErrGrokDesktopNotFound = errors.New("未找到 Grok Build 桌面版状态库")

// ErrGrokClientRunning 自动退出客户端失败（有未确认弹窗等）。
var ErrGrokClientRunning = errors.New("Grok Build 未能自动退出（可能有未确认的弹窗），请处理后重试")

// grokPatchKeys 修补目标键全集：后端指向 + 本地账号/套餐状态。
// storedServerBackendUrl / stripeMembershipType 为用户真机实测键名
// （2026-12-27，Cursor 3.36.4，free 套餐）；其余为公开 changelog
// 事实中的账号键。模型状态键未公开确认，模型注入走桥的
// AvailableModels 应答，未知项靠真机日志迭代。
var grokPatchKeys = []string{
	"cursorAuth/storedServerBackendUrl",
	"cursorAuth/accessToken",
	"cursorAuth/refreshToken",
	"cursorAuth/stripeMembershipType",
	"cursorAuth/stripeMembershipAuthId",
	"cursorAuth/stripeSubscriptionStatus",
	"cursorAuth/cachedEmail",
	"cursorAuth/cachedSignUpType",
}

// grokPatchValues 指向本地桥的修补值。本地令牌不含真实 Key；
// 套餐状态给可用值，使免费/未登录用户不被套餐锁挡住。
func grokPatchValues(instanceToken string, port int) map[string]string {
	if port <= 0 {
		port = DefaultBridgePort
	}
	return map[string]string{
		"cursorAuth/storedServerBackendUrl": fmt.Sprintf("http://127.0.0.1:%d", port),
		"cursorAuth/accessToken":            localAccountToken(instanceToken, "access"),
		"cursorAuth/refreshToken":           localAccountToken(instanceToken, "refresh"),
		// ultra + Google 签入类型借鉴 Cursor-Byok-Community 本地账号
		// 注入（MIT License, Copyright (c) 2026 leookun）。
		"cursorAuth/stripeMembershipType":     "ultra",
		"cursorAuth/stripeMembershipAuthId":   "local-token-helper",
		"cursorAuth/stripeSubscriptionStatus": "active",
		"cursorAuth/cachedEmail":              "local@example.invalid",
		"cursorAuth/cachedSignUpType":         "Google",
	}
}

// ---- state 路由键（cursorCreds + serverConfig）----
//
// 只改 cursorAuth/storedServerBackendUrl 不够：客户端实际路由读
// applicationUser 里的 cursorCreds 各 backendUrl 字段与
// cursorai/serverConfig 缓存。路由字段表借鉴 TF49/AI-Helper
// patcher 的 CURSOR_ROUTES（MIT License, Copyright (c) 2025
// Jason Young），变换/快照/还原逻辑为本项目自实现。
const (
	grokApplicationUserKey = "src.vs.platform.reactivestorage.browser.reactiveStorageServiceImpl.persistentStorage.applicationUser"
	grokServerConfigKey    = "cursorai/serverConfig"
)

var grokCursorRoutes = []struct{ field, def string }{
	{"backendUrl", "https://api2.cursor.sh"},
	{"originBackendUrl", "https://api.origin.cursor.com"},
	{"repoBackendUrl", "https://repo42.cursor.sh"},
	{"telemBackendUrl", "https://api3.cursor.sh"},
	{"cmdkBackendUrl", "https://api3.cursor.sh"},
	{"geoCppBackendUrl", "https://api4.cursor.sh"},
	{"cppConfigBackendUrl", "https://api4.cursor.sh"},
	{"bcProxyUrl", "https://api2.cursor.sh"},
	{"cppBackendUrl", ""},
	{"agentBackendUrlPrivacy", "https://agent.api5.cursor.sh"},
	{"agentBackendUrlNonPrivacy", "https://agentn.api5.cursor.sh"},
}

func grokRouteValue(field, url string) any {
	if strings.HasPrefix(field, "agentBackend") {
		return map[string]any{"default": url}
	}
	return url
}

func grokRouteURL(v any) string {
	if m, ok := v.(map[string]any); ok {
		s, _ := m["default"].(string)
		return s
	}
	s, _ := v.(string)
	return s
}

// patchGrokApplicationUserRoutes 把 cursorCreds 全部路由指向本地桥。
// 返回 (新文本, 是否有 cursorCreds, error)；无 cursorCreds 时不改。
func patchGrokApplicationUserRoutes(text, local string) (string, bool, error) {
	var user map[string]any
	if err := json.Unmarshal([]byte(text), &user); err != nil {
		return "", false, fmt.Errorf("Grok Build applicationUser 状态解析失败，未改动: %w", err)
	}
	creds, ok := user["cursorCreds"].(map[string]any)
	if !ok {
		return "", false, nil
	}
	for _, r := range grokCursorRoutes {
		creds[r.field] = grokRouteValue(r.field, local)
	}
	out, err := json.Marshal(user)
	if err != nil {
		return "", false, err
	}
	return string(out), true, nil
}

// grokApplicationUserRoutesState 路由状态：present=有 cursorCreds，
// patched=全部字段指向本地桥。
func grokApplicationUserRoutesState(text, local string) (present, patched bool) {
	var user map[string]any
	if json.Unmarshal([]byte(text), &user) != nil {
		return false, false
	}
	creds, ok := user["cursorCreds"].(map[string]any)
	if !ok {
		return false, false
	}
	for _, r := range grokCursorRoutes {
		if grokRouteURL(creds[r.field]) != local {
			return true, false
		}
	}
	return true, true
}

// revertGrokApplicationUserRoutes 无快照兜底：指向本地的路由字段
// 还原为官方默认（cppBackendUrl 无默认则删除）。
func revertGrokApplicationUserRoutes(text, local string) (string, bool) {
	var user map[string]any
	if json.Unmarshal([]byte(text), &user) != nil {
		return "", false
	}
	creds, ok := user["cursorCreds"].(map[string]any)
	if !ok {
		return "", false
	}
	changed := false
	for _, r := range grokCursorRoutes {
		if grokRouteURL(creds[r.field]) != local {
			continue
		}
		if r.def == "" {
			delete(creds, r.field)
		} else {
			creds[r.field] = grokRouteValue(r.field, r.def)
		}
		changed = true
	}
	if !changed {
		return "", false
	}
	out, err := json.Marshal(user)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// readGrokStateText 读单个 state 键文本（不存在返回 ok=false）。
func readGrokStateText(dbPath, key string) (string, bool) {
	db, err := openGrokStateDB(dbPath)
	if err != nil {
		return "", false
	}
	defer db.Close()
	var v []byte
	if err := db.QueryRow(`SELECT value FROM ItemTable WHERE key=?`, key).Scan(&v); err != nil {
		return "", false
	}
	return string(v), true
}

// grokStateDBCandidates 状态库候选路径（与安装目录同一顺序：
// Grok Build 在前、Cursor 在后，同一安装对象配对，见 grokbundle.go）。
func grokStateDBCandidates(home, goos string) []string {
	var out []string
	for _, inst := range grokInstallCandidates(home, goos) {
		out = append(out, inst.DBPath)
	}
	return out
}

// grokStateDBPath 定位状态库（统一安装对象）；Engine.GrokStateDBPath 可注入（测试）。
func (e *Engine) grokStateDBPath() (string, error) {
	inst, ok := e.resolveGrokInstall()
	if !ok || !inst.HasDB {
		return "", ErrGrokDesktopNotFound
	}
	return inst.DBPath, nil
}

// grokClientRunning 检测桌面客户端进程（可注入以便测试）。
func (e *Engine) grokClientRunning() bool {
	if e.GrokProcessCheck != nil {
		return e.GrokProcessCheck()
	}
	return detectGrokClientProcess()
}

// quitGrokClient 自动完全退出客户端（零手动：配置前自动关、配置后自动重开）。
// 按统一安装对象的同名应用退出，不再写死旧名 Cursor。
func (e *Engine) quitGrokClient() error {
	if e.GrokQuitOverride != nil {
		return e.GrokQuitOverride()
	}
	name := "Cursor"
	if inst, ok := e.resolveGrokInstall(); ok && inst.Name != "" {
		name = inst.Name
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("osascript", "-e", `tell application "`+name+`" to quit`)
	case "windows":
		cmd = exec.Command("taskkill", "/IM", name+".exe")
	default:
		cmd = exec.Command("pkill", "-f", name)
	}
	_ = cmd.Run()
	for i := 0; i < 50; i++ {
		if !e.grokClientRunning() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return ErrGrokClientRunning
}

// launchGrokClient 自动重开客户端。withEnv=true 时直接启动二进制
// 并带本地桥 env（CURSOR_PRIVATE_INFERENCE_CONFIG 等）：旧实现
// open -a 不传 env，私有推理 TOML 从未被客户端读到（2026-12-28
// 拦截根因之一）。还原官方后 withEnv=false，普通启动。
func (e *Engine) launchGrokClient(withEnv bool) {
	if e.GrokLaunchOverride != nil {
		e.GrokLaunchOverride()
		return
	}
	inst, ok := e.resolveGrokInstall()
	if !ok || !inst.HasApp {
		// 安装目录未知时退回按名打开（无 env，至少能开）。
		name := "Cursor"
		if ok && inst.Name != "" {
			name = inst.Name
		}
		switch runtime.GOOS {
		case "darwin":
			_ = exec.Command("open", "-a", name).Start()
		case "windows":
			if local := os.Getenv("LOCALAPPDATA"); local != "" {
				_ = exec.Command(filepath.Join(local, "Programs", name, name+".exe")).Start()
			}
		default:
			_ = exec.Command("cursor").Start()
		}
		return
	}
	s, _ := e.LoadSettings()
	token, piPath := "", ""
	if withEnv {
		token = s.BridgeToken
		piPath = e.grokPrivateInferencePath()
	}
	name, args, env := grokLaunchCommand(runtime.GOOS, inst.AppDir, DefaultBridgePort,
		token, piPath, grokClientVersion(inst.AppDir))
	cmd := exec.Command(name, args...)
	if withEnv {
		cmd.Env = append(os.Environ(), env...)
	}
	_ = cmd.Start()
}

// withGrokClientStopped 运行中先自动退出，fn 完成后自动重开
// （relaunchWithEnv：修补后带本地桥 env 重开，还原后普通重开）。
func (e *Engine) withGrokClientStopped(fn func() error, relaunchWithEnv bool) error {
	wasRunning := e.grokClientRunning()
	if wasRunning {
		if err := e.quitGrokClient(); err != nil {
			return err
		}
	}
	err := fn()
	if wasRunning {
		e.launchGrokClient(relaunchWithEnv)
	}
	return err
}

func detectGrokClientProcess() bool {
	if runtime.GOOS == "windows" {
		out, err := exec.Command("tasklist", "/FO", "CSV", "/NH").Output()
		if err != nil {
			return false
		}
		return processListHasGrok(string(out))
	}
	out, err := exec.Command("ps", "-axo", "comm=").Output()
	if err != nil {
		return false
	}
	return processListHasGrok(string(out))
}

// processListHasGrok 解析进程列表输出（ps comm / tasklist CSV），
// 匹配 Cursor / Grok Build 主进程与 Helper 子进程。
func processListHasGrok(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		// tasklist CSV 第一列是带引号的映像名。
		if strings.HasPrefix(name, "\"") {
			if end := strings.Index(name[1:], "\""); end >= 0 {
				name = name[1 : 1+end]
			}
		}
		base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
		base = strings.TrimSuffix(base, ".exe")
		if base == "Cursor" || base == "Grok Build" ||
			strings.HasPrefix(base, "Cursor Helper") ||
			strings.HasPrefix(base, "Grok Build Helper") {
			return true
		}
	}
	return false
}

// ---- 目标键快照 ----

type grokStateValue struct {
	Present bool   `json:"present"`
	Value   []byte `json:"value,omitempty"` // JSON 中 base64，逐字保存
	// Type 是 sqlite 存储类型（text/blob）。必须原样写回：把文本键
	// 以 []byte 写入会变成 blob，客户端 storage 初始化读到 Buffer
	// 调 startsWith 直接失败（2026-12-27 真机 unable to open local
	// storage 根因）。旧快照无此字段时按可打印 UTF-8 推断为 text，
	// 顺带修复已被旧版写成 blob 的键。
	Type string `json:"type,omitempty"`
}

type grokStateSnapshot struct {
	DBPath    string                    `json:"dbPath"`
	CreatedAt time.Time                 `json:"createdAt"`
	Values    map[string]grokStateValue `json:"values"`
}

func (e *Engine) grokSnapshotPath() string {
	return filepath.Join(e.BackupDir(), "grok-build", "state-snapshot.json")
}

func openGrokStateDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(3000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func readGrokKeys(tx *sql.Tx, keys []string) (map[string]grokStateValue, error) {
	out := map[string]grokStateValue{}
	for _, k := range keys {
		var v []byte
		var typ string
		err := tx.QueryRow(`SELECT value, typeof(value) FROM ItemTable WHERE key=?`, k).Scan(&v, &typ)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			out[k] = grokStateValue{Present: false}
		case err != nil:
			return nil, err
		default:
			out[k] = grokStateValue{Present: true, Value: append([]byte(nil), v...), Type: typ}
		}
	}
	return out, nil
}

func writeGrokKeys(tx *sql.Tx, values map[string]grokStateValue) error {
	for k, v := range values {
		if !v.Present {
			if _, err := tx.Exec(`DELETE FROM ItemTable WHERE key=?`, k); err != nil {
				return err
			}
			continue
		}
		// 文本键必须以 string 绑定（text 存储类），blob 键才用 []byte。
		var bind any = string(v.Value)
		if v.Type == "blob" {
			bind = v.Value
		}
		if _, err := tx.Exec(`INSERT INTO ItemTable(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, bind); err != nil {
			return err
		}
	}
	return nil
}

// PatchGrokDesktop 修补桌面客户端指向本地桥（多策略组合，见
// grokbundle.go）：bundle JS 后端地址 + state.vscdb 键组合 +
// settings.json + 私有推理 TOML。客户端运行中拒绝；任一步失败
// 回滚已完成的步骤。桌面版未安装返回 ErrGrokDesktopNotFound。
func (e *Engine) PatchGrokDesktop(instanceToken string, port int, model string) error {
	dbPath, err := e.grokStateDBPath()
	if err != nil {
		return err
	}
	return e.withGrokClientStopped(func() error {
		return e.patchGrokDesktopStopped(dbPath, instanceToken, port, model)
	}, true)
}

func (e *Engine) patchGrokDesktopStopped(dbPath, instanceToken string, port int, model string) error {
	if err := e.patchGrokBundle(port); err != nil {
		return err
	}
	if err := e.patchGrokGates(); err != nil {
		_ = e.restoreGrokBundle()
		return err
	}
	values := map[string]grokStateValue{}
	for k, v := range grokPatchValues(instanceToken, port) {
		values[k] = grokStateValue{Present: true, Value: []byte(v), Type: "text"}
	}
	// 路由键：applicationUser cursorCreds 全字段 + serverConfig 域名。
	local := grokLocalBackend(port)
	if text, ok := readGrokStateText(dbPath, grokApplicationUserKey); ok {
		updated, present, err := patchGrokApplicationUserRoutes(text, local)
		if err != nil {
			_ = e.restoreGrokGates()
			_ = e.restoreGrokBundle()
			return err
		}
		if present {
			values[grokApplicationUserKey] = grokStateValue{Present: true, Value: []byte(updated), Type: "text"}
		}
	}
	if text, ok := readGrokStateText(dbPath, grokServerConfigKey); ok {
		patched, _ := patchGrokBackendAddress([]byte(text), port)
		if grokOfficialResidual.Match(patched) {
			_ = e.restoreGrokGates()
			_ = e.restoreGrokBundle()
			return fmt.Errorf("Grok Build serverConfig 含无法安全替换的官方后端地址形态，未改动")
		}
		if string(patched) != text || grokHasLocalBackend(patched, port) {
			values[grokServerConfigKey] = grokStateValue{Present: true, Value: patched, Type: "text"}
		}
	}
	if err := e.applyGrokState(dbPath, values, true); err != nil {
		_ = e.restoreGrokGates()
		_ = e.restoreGrokBundle()
		return err
	}
	if err := e.writeGrokPrivateInference(port, model); err != nil {
		_ = e.restoreGrokStateOnly(dbPath)
		_ = e.restoreGrokGates()
		_ = e.restoreGrokBundle()
		return err
	}
	if err := e.patchGrokUserSettings(dbPath); err != nil {
		_ = os.Remove(e.grokPrivateInferencePath())
		_ = e.restoreGrokStateOnly(dbPath)
		_ = e.restoreGrokGates()
		_ = e.restoreGrokBundle()
		return err
	}
	// 全组合写后严格校验：任一项未生效报错回滚，不报部分成功。
	if st := e.GrokDesktopStatus(); !st.Patched {
		_ = e.restoreGrokUserSettings()
		_ = os.Remove(e.grokPrivateInferencePath())
		_ = e.restoreGrokStateOnly(dbPath)
		_ = e.restoreGrokGates()
		_ = e.restoreGrokBundle()
		return fmt.Errorf("Grok Build 桌面修补未完全生效，已回滚：%s", strings.Join(st.Issues, "；"))
	}
	return nil
}

// RestoreGrokDesktop 一键还原官方：逐字还原 state 键、bundle 文件、
// settings 键并删除私有推理 TOML；无快照时只移除可识别的本地注入。
// 还原后客户端可正常打开官方（拦截解除）。客户端运行中拒绝并提示。
func (e *Engine) RestoreGrokDesktop() error {
	dbPath, err := e.grokStateDBPath()
	if err != nil {
		// 状态库不存在也尝试还原 bundle/settings。
		_ = e.restoreGrokGates()
		_ = e.restoreGrokBundle()
		_ = e.restoreGrokUserSettings()
		_ = os.Remove(e.grokPrivateInferencePath())
		return err
	}
	return e.withGrokClientStopped(func() error {
		return e.restoreGrokDesktopStopped(dbPath)
	}, false)
}

func (e *Engine) restoreGrokDesktopStopped(dbPath string) error {
	if err := e.restoreGrokStateOnly(dbPath); err != nil {
		return err
	}
	if err := e.restoreGrokGates(); err != nil {
		return err
	}
	if err := e.restoreGrokBundle(); err != nil {
		return err
	}
	if err := e.restoreGrokUserSettings(); err != nil {
		return err
	}
	_ = os.Remove(e.grokPrivateInferencePath())
	return nil
}

// HealGrokDesktopIfNeeded 客户端更新覆盖修补后的自愈：曾修补
// （manifest 在）、桥开启、当前严格判定未生效、客户端未运行时，
// 应用启动自动重跑一键修补；客户端运行中不打断，状态如实显示
// 未生效项，用户重新一键配置即可。返回是否执行了自愈。
func (e *Engine) HealGrokDesktopIfNeeded(s *Settings) bool {
	if s == nil || !s.BridgeEnabledOrDefault() || s.BridgeToken == "" {
		return false
	}
	if _, err := os.Stat(e.grokBundleManifestPath()); err != nil {
		return false // 从未修补过，不自愈
	}
	if e.GrokDesktopStatus().Patched || e.grokClientRunning() {
		return false
	}
	err := e.PatchGrokDesktop(s.BridgeToken, DefaultBridgePort, s.Model)
	if e.bridge != nil {
		kv := map[string]any{"ok": err == nil}
		if err != nil {
			kv["err"] = err.Error()
		}
		e.bridge.logger().log("grok-self-heal", kv, s.APIKey, s.BridgeToken)
	}
	return err == nil
}

// restoreGrokStateOnly 只还原 state.vscdb 目标键。
func (e *Engine) restoreGrokStateOnly(dbPath string) error {
	snapPath := e.grokSnapshotPath()
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		if os.IsNotExist(err) {
			return e.removeGrokInjection(dbPath)
		}
		return err
	}
	var snap grokStateSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return fmt.Errorf("Grok Build 状态快照损坏，未改动客户端: %w", err)
	}
	if err := e.applyGrokState(dbPath, snap.Values, false); err != nil {
		return err
	}
	_ = os.Remove(snapPath)
	return nil
}

// applyGrokState 事务写入目标键；snapshotFirst 时先落盘首次快照。
func (e *Engine) applyGrokState(dbPath string, values map[string]grokStateValue, snapshotFirst bool) error {
	db, err := openGrokStateDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("打开 Grok Build 状态库失败（未改动）: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // 成功 Commit 后为 no-op

	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	current, err := readGrokKeys(tx, keys)
	if err != nil {
		return fmt.Errorf("读取 Grok Build 状态键失败（未改动）: %w", err)
	}
	snapPath := e.grokSnapshotPath()
	snapCreated := false
	if snapshotFirst {
		// 已有快照但本次新增目标键（如路由键后出现）：把新键原值
		// 并入快照，保证恢复原样能逐字还原全部键。
		if raw, err := os.ReadFile(snapPath); err == nil {
			var snap grokStateSnapshot
			if json.Unmarshal(raw, &snap) == nil {
				merged := false
				for k, v := range current {
					if _, ok := snap.Values[k]; !ok {
						snap.Values[k] = v
						merged = true
					}
				}
				if merged {
					if data, err := json.MarshalIndent(snap, "", "  "); err == nil {
						_ = writeFileAtomic(snapPath, append(data, '\n'), 0o600)
					}
				}
			}
		}
		if _, err := os.Stat(snapPath); os.IsNotExist(err) {
			snap := grokStateSnapshot{DBPath: dbPath, CreatedAt: time.Now(), Values: current}
			data, err := json.MarshalIndent(snap, "", "  ")
			if err != nil {
				return err
			}
			if err := writeFileAtomic(snapPath, append(data, '\n'), 0o600); err != nil {
				return fmt.Errorf("保存 Grok Build 状态快照失败，已取消修补: %w", err)
			}
			snapCreated = true
		}
	}
	// 每次写入前另存带时间戳的历史快照（可追溯，不覆盖旧版）。
	hist := grokStateSnapshot{DBPath: dbPath, CreatedAt: time.Now(), Values: current}
	if data, err := json.MarshalIndent(hist, "", "  "); err == nil {
		histPath := filepath.Join(e.BackupDir(), "grok-build", "history",
			time.Now().Format("20060102-150405.000")+"-state-snapshot.json")
		_ = writeFileAtomic(histPath, append(data, '\n'), 0o600)
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		if snapCreated {
			_ = os.Remove(snapPath) // 修补未生效，不留假快照
		}
		return err
	}
	if err := writeGrokKeys(tx, values); err != nil {
		return rollback(fmt.Errorf("写入 Grok Build 状态键失败，已回滚: %w", err))
	}
	// 写后校验读回（同一事务内），不一致即回滚。
	back, err := readGrokKeys(tx, keys)
	if err != nil {
		return rollback(fmt.Errorf("校验 Grok Build 状态键失败，已回滚: %w", err))
	}
	for k, want := range values {
		got := back[k]
		if got.Present != want.Present || string(got.Value) != string(want.Value) {
			return rollback(fmt.Errorf("Grok Build 状态键 %s 写入校验不一致，已回滚", k))
		}
	}
	if err := tx.Commit(); err != nil {
		if snapCreated {
			_ = os.Remove(snapPath)
		}
		return fmt.Errorf("提交 Grok Build 状态修补失败: %w", err)
	}
	return nil
}

// removeGrokInjection 无快照兜底：仅当后端键指向本机桥时才移除
// 注入键并把后端还原为官方地址，避免误伤用户真实登录状态。
func (e *Engine) removeGrokInjection(dbPath string) error {
	db, err := openGrokStateDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	current, err := readGrokKeys(tx, grokPatchKeys)
	if err != nil {
		return err
	}
	backend := string(current["cursorAuth/storedServerBackendUrl"].Value)
	local := grokLocalBackend(DefaultBridgePort)
	routeText, _ := readGrokStateText(dbPath, grokApplicationUserKey)
	_, routesPatched := grokApplicationUserRoutesState(routeText, local)
	serverText, _ := readGrokStateText(dbPath, grokServerConfigKey)
	if !strings.HasPrefix(backend, "http://127.0.0.1:") && !routesPatched &&
		!grokHasLocalBackend([]byte(serverText), DefaultBridgePort) {
		return nil // 未被修补过，不动
	}
	values := map[string]grokStateValue{
		"cursorAuth/storedServerBackendUrl":   {Present: true, Value: []byte("https://api2.cursor.sh")},
		"cursorAuth/accessToken":              {Present: false},
		"cursorAuth/refreshToken":             {Present: false},
		"cursorAuth/stripeMembershipType":     {Present: true, Value: []byte("free")},
		"cursorAuth/stripeMembershipAuthId":   {Present: false},
		"cursorAuth/stripeSubscriptionStatus": {Present: false},
		"cursorAuth/cachedEmail":              {Present: false},
		"cursorAuth/cachedSignUpType":         {Present: false},
	}
	if reverted, changed := revertGrokApplicationUserRoutes(routeText, local); changed {
		values[grokApplicationUserKey] = grokStateValue{Present: true, Value: []byte(reverted), Type: "text"}
	}
	if grokHasLocalBackend([]byte(serverText), DefaultBridgePort) {
		values[grokServerConfigKey] = grokStateValue{Present: true,
			Value: reverseGrokBackendAddress([]byte(serverText)), Type: "text"}
	}
	if err := writeGrokKeys(tx, values); err != nil {
		return err
	}
	return tx.Commit()
}
