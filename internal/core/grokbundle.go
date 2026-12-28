// Grok Build desktop routing strategies: bundle patch + launch flags.
package core

// 导向机制（多策略，按客户端版本探测；只参考公开行为，不抄代码）：
//
// 真机实测（2026-12-27/28，Cursor 3.36.4）：只改 state.vscdb 的
// storedServerBackendUrl 会被客户端本地拦截（「已切换到其他服务器」
// 锁窗口、零网络请求，桥日志无请求）。公开资料的现行最小组合
// （TF49 教程行为、cursor-byok 社区版/AnyCursor 机制借鉴，三者均
// MIT，按仓库许可红线只借鉴行为自实现、不复制代码）：
//  1. 修补安装目录 resources/app 内双 workbench（desktop+glass）JS
//     中的后端地址为本地桥，并同步 product.json 校验和；
//  2. 同步 state.vscdb 后端键 + 本地账号令牌/会员键组合（grokstate.go）；
//  3. 用户 settings.json 关闭 HTTP/2、开启代理支持；
//  4. ≤3.33 另可用启动参数 --test-backend-url + 环境变量
//     MOLTEN_GLASS_BACKEND_URL（3.34+ release 明确忽略，仅旧版辅助）；
//  5. 3.34+ 私有推理路径：写 private-inference TOML 指向本地桥
//     /v1（responses），启动时以 CURSOR_PRIVATE_INFERENCE_CONFIG
//     传入；3.35+ 有服务端 AdmitRun 权益校验，未必放行，如实提示。
//
// 严格判定（2026-12-28 真机假阳性根因修复）：状态「已修补」必须
// 双 workbench 含本地地址且无官方残留 + product.json 校验和一致 +
// state 后端同指本地 + settings/TOML 生效，全部成立才成立；任一
// 未生效界面逐项列明，禁止 manifest 存在或单键本地就报已修补。
// 修补同样严格：双文件都必须处理、地址形态变体全扫描、写后复读
// 校验、残留官方地址报错回滚，禁止部分成功报成功。
//
// 全部修补先备份、可一键逐字还原；客户端更新覆盖修补后，应用
// 启动自愈重跑修补（桥开启且曾修补、客户端未运行，见 grokstate.go）。

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
// 双文件都必须处理：任一缺失/读不到/无官方地址形态即报错，
// 不再跳过单个文件报部分成功（2026-12-28 假阳性根因之一）。
var grokWorkbenchFiles = []string{
	"out/vs/workbench/workbench.desktop.main.js",
	"out/vs/workbench/workbench.glass.main.js",
}

// ---- 统一安装对象（新旧名同一顺序、同一对象）----

// grokInstall 一个桌面客户端安装对象：应用目录与状态库必须同名
// 配对（Grok Build 优先于 Cursor，处处同一顺序），禁止应用目录
// 修新名、状态库改旧名这种修错对象。
type grokInstall struct {
	Name    string   // "Grok Build" 或 "Cursor"
	AppDirs []string // resources/app 候选（同名多个位置）
	DBPath  string   // state.vscdb 路径
	AppDir  string   // 解析后实际存在的 resources/app（可空）
	HasApp  bool
	HasDB   bool
}

func grokInstallCandidates(home, goos string) []grokInstall {
	switch goos {
	case "darwin":
		mk := func(name string) grokInstall {
			return grokInstall{
				Name: name,
				AppDirs: []string{
					filepath.Join("/Applications", name+".app", "Contents", "Resources", "app"),
					filepath.Join(home, "Applications", name+".app", "Contents", "Resources", "app"),
				},
				DBPath: filepath.Join(home, "Library", "Application Support", name,
					"User", "globalStorage", "state.vscdb"),
			}
		}
		return []grokInstall{mk("Grok Build"), mk("Cursor")}
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		return []grokInstall{
			{
				Name:    "Grok Build",
				AppDirs: []string{filepath.Join(local, "Programs", "Grok Build", "resources", "app")},
				DBPath:  filepath.Join(appData, "Grok Build", "User", "globalStorage", "state.vscdb"),
			},
			{
				Name: "Cursor",
				AppDirs: []string{
					filepath.Join(local, "Programs", "Cursor", "resources", "app"),
					filepath.Join(local, "Programs", "cursor", "resources", "app"),
				},
				DBPath: filepath.Join(appData, "Cursor", "User", "globalStorage", "state.vscdb"),
			},
		}
	default:
		return []grokInstall{
			{
				Name: "Grok Build",
				AppDirs: []string{
					"/opt/Grok Build/resources/app",
					filepath.Join(home, ".local", "share", "grok-build", "resources", "app"),
				},
				DBPath: filepath.Join(home, ".config", "Grok Build", "User", "globalStorage", "state.vscdb"),
			},
			{
				Name: "Cursor",
				AppDirs: []string{
					"/usr/share/cursor/resources/app",
					"/opt/Cursor/resources/app",
					filepath.Join(home, ".local", "share", "cursor", "resources", "app"),
				},
				DBPath: filepath.Join(home, ".config", "Cursor", "User", "globalStorage", "state.vscdb"),
			},
		}
	}
}

// grokAppDirCandidates 安装目录 resources/app 候选（与状态库同一
// 顺序：Grok Build 在前、Cursor 在后）。
func grokAppDirCandidates(home, goos string) []string {
	var out []string
	for _, inst := range grokInstallCandidates(home, goos) {
		out = append(out, inst.AppDirs...)
	}
	return out
}

// resolveGrokInstall 解析唯一安装对象：优先应用目录与状态库都
// 存在的同名对象，其次任一存在的第一个；测试注入路径直接采用。
func (e *Engine) resolveGrokInstall() (grokInstall, bool) {
	if e.GrokAppDir != "" || e.GrokStateDBPath != "" {
		inst := grokInstall{Name: "Cursor", AppDir: e.GrokAppDir, DBPath: e.GrokStateDBPath}
		if strings.Contains(e.GrokAppDir, "Grok Build") || strings.Contains(e.GrokStateDBPath, "Grok Build") {
			inst.Name = "Grok Build"
		}
		if inst.AppDir != "" {
			if _, err := os.Stat(filepath.Join(inst.AppDir, "product.json")); err == nil {
				inst.HasApp = true
			}
		}
		if inst.DBPath != "" {
			if _, err := os.Stat(inst.DBPath); err == nil {
				inst.HasDB = true
			}
		}
		return inst, inst.HasApp || inst.HasDB
	}
	var firstPartial *grokInstall
	for _, cand := range grokInstallCandidates(e.HomeDir, runtime.GOOS) {
		inst := cand
		for _, d := range inst.AppDirs {
			if _, err := os.Stat(filepath.Join(d, "product.json")); err == nil {
				inst.AppDir, inst.HasApp = d, true
				break
			}
		}
		if _, err := os.Stat(inst.DBPath); err == nil {
			inst.HasDB = true
		}
		if inst.HasApp && inst.HasDB {
			return inst, true
		}
		if (inst.HasApp || inst.HasDB) && firstPartial == nil {
			cp := inst
			firstPartial = &cp
		}
	}
	if firstPartial != nil {
		return *firstPartial, true
	}
	return grokInstall{}, false
}

func (e *Engine) grokAppDir() (string, error) {
	inst, ok := e.resolveGrokInstall()
	if !ok || !inst.HasApp {
		return "", ErrGrokDesktopNotFound
	}
	return inst.AppDir, nil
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

// ---- 官方后端地址形态变体 ----

// grokOfficialHosts 官方后端域名全集。只换 api2 会漏掉 agent/api3/
// api4/api5 等路由，客户端仍可能直连官方或被本地拦截。域名表借鉴
// TF49/AI-Helper 公开实现（MIT License, Copyright (c) 2025 Jason
// Young），形态变体与替换逻辑为本项目自实现。
var grokOfficialHosts = []string{
	"agentn.api5.cursor.sh",
	"agent.api5.cursor.sh",
	"api.origin-staging.cursor.com",
	"api.origin.cursor.com",
	"api.cursor.com",
	"repo42.cursor.sh",
	"api2.cursor.sh",
	"api3.cursor.sh",
	"api4.cursor.sh",
	"api5.cursor.sh",
	"api.cursor.sh",
}

// grokOfficialVariants 官方后端地址的全部已知形态：带 scheme、
// 转义斜杠、默认端口、正则转义 host、裸 host。只替换精确字符串
// https://api2.cursor.sh 会漏掉其余形态，残留形态即本地拦截源。
// 替换保持原形态（转义仍转义、裸 host 仍裸 host:port）。
func grokOfficialVariants(port int) []struct {
	re   *regexp.Regexp
	repl string
} {
	local := fmt.Sprintf("127.0.0.1:%d", port)
	var out []struct {
		re   *regexp.Regexp
		repl string
	}
	add := func(pattern, repl string) {
		out = append(out, struct {
			re   *regexp.Regexp
			repl string
		}{regexp.MustCompile(pattern), repl})
	}
	for _, host := range grokOfficialHosts {
		h := regexp.QuoteMeta(host)
		he := strings.ReplaceAll(h, `\.`, `\\.`)
		add(`(?i)https:\\/\\/`+h+`(?::443)?`, `http:\/\/`+local)
		add(`(?i)http:\\/\\/`+h+`(?::80)?`, `http:\/\/`+local)
		add(`(?i)https://`+h+`(?::443)?`, "http://"+local)
		add(`(?i)http://`+h+`(?::80)?`, "http://"+local)
		add(`(?i)`+he, `127\.0\.0\.1:`+strconv.Itoa(port))
		// 裸 host：前置字符不能是域名字符，避免误伤更长域名尾段。
		add(`(?i)(^|[^A-Za-z0-9.\-])`+h+`(?::443|:80)?`, "${1}"+local)
	}
	// agent 开头的地域节点域名（agentn.global.api5、agent*-gcpp-* 等）。
	add(`(?i)https:\\/\\/agent[a-zA-Z0-9_.\-]*\.cursor\.sh`, `http:\/\/`+local)
	add(`(?i)https://agent[a-zA-Z0-9_.\-]*\.cursor\.sh`, "http://"+local)
	add(`(?i)(^|[^A-Za-z0-9.\-])agent[a-zA-Z0-9_.\-]*\.cursor\.sh`, "${1}"+local)
	return out
}

// grokOfficialResidual 替换后仍算官方残留的形态（含 %2e、\u002e
// 等无法安全替换的编码形态）：出现即报错，不报成功。
var grokOfficialResidual = regexp.MustCompile(
	`(?i)(?:^|[^A-Za-z0-9\-])(?:api[0-9]?|agent[a-z0-9_.\-]*|repo42)(?:\.|\\\.|%2e|\\u002e)(?:cursor(?:\.|\\\.|%2e|\\u002e)(?:sh|com)|origin(?:-staging)?(?:\.|\\\.|%2e|\\u002e)cursor(?:\.|\\\.|%2e|\\u002e)com)`)

// patchGrokBackendAddress 把全部官方地址形态替换为本地桥，返回
// 替换后内容与替换处数。
func patchGrokBackendAddress(data []byte, port int) ([]byte, int) {
	out := data
	n := 0
	for _, v := range grokOfficialVariants(port) {
		n += len(v.re.FindAll(out, -1))
		out = v.re.ReplaceAll(out, []byte(v.repl))
	}
	return out, n
}

var grokLivePreviewLocal = regexp.MustCompile(
	`livePreviewUrl:["']http://127\.0\.0\.1:[0-9]+[^"']*["']`)

// grokHasLocalBackend 是否含本地桥地址。glass 内置 livePreviewUrl
// 示例本身就是 loopback，不算已接管后端（借鉴 AI-Helper 的
// bridge_target 判定，MIT，见 grokOfficialHosts 署名）。
func grokHasLocalBackend(data []byte, port int) bool {
	stripped := grokLivePreviewLocal.ReplaceAll(data, nil)
	return bytes.Contains(stripped, []byte(fmt.Sprintf("127.0.0.1:%d", port)))
}

type grokBundleFile struct {
	Rel      string `json:"rel"`
	Backup   string `json:"backup"`
	SHA256   string `json:"sha256"`
	Replaced int    `json:"replaced"`
	// WasPatched 备份时文件已被修补（部分修补遗留、无原始备份）：
	// 还原时在备份内容上反向替换回官方地址。
	WasPatched bool `json:"wasPatched,omitempty"`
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

// readGrokProductChecksums 读 product.json 并校验 checksums 含双
// workbench 键；缺失/解析失败即报错（校验和同步是修补成立条件，
// 禁止静默不做）。
func readGrokProductChecksums(appDir string) (product map[string]any, sums map[string]any, raw []byte, err error) {
	raw, err = os.ReadFile(filepath.Join(appDir, "product.json"))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("读取 Grok Build product.json 失败，未改动任何文件: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&product); err != nil {
		return nil, nil, nil, fmt.Errorf("解析 Grok Build product.json 失败，未改动任何文件: %w", err)
	}
	sums, ok := product["checksums"].(map[string]any)
	if !ok {
		return nil, nil, nil, fmt.Errorf("Grok Build product.json 无 checksums 校验和表，无法同步校验和，未改动任何文件")
	}
	for _, rel := range grokWorkbenchFiles {
		key := strings.TrimPrefix(rel, "out/")
		if _, ok := sums[key].(string); !ok {
			return nil, nil, nil, fmt.Errorf("Grok Build product.json checksums 缺少 %s，无法同步校验和，未改动任何文件", key)
		}
	}
	return product, sums, raw, nil
}

// patchGrokBundle 修补双 workbench JS 后端地址 + product.json 校验和。
// 严格模式：双文件都必须存在且处理成功（官方形态全替换或已指向
// 本地且无残留）、校验和必须同步、写后逐项复读校验；任一失败
// 回滚并报错，禁止部分成功报成功。先备份原文件（同版本已有有效
// 备份不覆盖）。
func (e *Engine) patchGrokBundle(port int) error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return err
	}
	if port <= 0 {
		port = DefaultBridgePort
	}
	manifestPath := e.grokBundleManifestPath()
	backupDir := filepath.Join(e.BackupDir(), "grok-build", "bundle")
	version := grokClientVersion(appDir)

	product, sums, productOrig, err := readGrokProductChecksums(appDir)
	if err != nil {
		return err
	}

	type pending struct {
		rel        string
		path       string
		original   []byte
		patched    []byte
		replaced   int
		wasPatched bool // 修补前已指向本地（无官方残留）
	}
	var pend []pending
	for _, rel := range grokWorkbenchFiles {
		path := filepath.Join(appDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("读取 Grok Build 客户端文件 %s 失败，未改动任何文件（双 workbench 必须都可修补）: %w", rel, err)
		}
		patched, n := patchGrokBackendAddress(data, port)
		// 3.34+ workbench 私有推理开关门控（并入 bundle 备份/校验和）。
		if grokGateRequired(version) && !grokWorkbenchGatePatch.marker.Match(patched) {
			if !grokWorkbenchGatePatch.pattern.Match(patched) {
				return fmt.Errorf("Grok Build 客户端文件 %s 私有推理开关形态未识别（版本 %s 可能不兼容），未改动任何文件", rel, version)
			}
			patched = grokWorkbenchGatePatch.pattern.ReplaceAll(patched, []byte(grokWorkbenchGatePatch.repl))
			n++
		}
		if grokOfficialResidual.Match(patched) {
			return fmt.Errorf("Grok Build 客户端文件 %s 含无法安全替换的官方后端地址形态，未改动任何文件；请恢复原样或重装客户端后重试", rel)
		}
		wasPatched := n == 0 && grokHasLocalBackend(data, port)
		if n == 0 && !wasPatched {
			return fmt.Errorf("在 Grok Build 客户端文件 %s 中未找到官方后端地址任何形态（版本 %s 可能不兼容），未改动任何文件；终端版配置仍可用", rel, version)
		}
		pend = append(pend, pending{rel, path, data, patched, n, wasPatched})
	}

	var existing *grokBundleManifest
	if raw, err := os.ReadFile(manifestPath); err == nil {
		var m grokBundleManifest
		if json.Unmarshal(raw, &m) == nil {
			existing = &m
		}
	}
	// 备份属于另一个安装对象（新旧名切换）：归档旧备份，不拿它
	// 还原/覆盖当前对象。
	if existing != nil && existing.AppDir != "" && existing.AppDir != appDir {
		stamp := time.Now().Format("20060102-150405")
		_ = os.Rename(backupDir, backupDir+"-stale-"+stamp)
		_ = os.Rename(manifestPath, manifestPath+".stale-"+stamp)
		existing = nil
	}
	// 客户端已更新（版本变化）且文件回到官方原样：旧备份作废重备。
	anyOfficial := false
	for _, p := range pend {
		if p.replaced > 0 {
			anyOfficial = true
		}
	}
	if existing != nil && existing.Version != version && anyOfficial {
		existing = nil
		_ = os.RemoveAll(backupDir)
		_ = os.Remove(manifestPath)
	}
	// 全部已修补但无原始备份：拒绝（无法逐字还原，不报假成功）。
	allPatched := true
	for _, p := range pend {
		if !p.wasPatched {
			allPatched = false
		}
	}
	if allPatched && existing == nil {
		return fmt.Errorf("Grok Build 客户端文件已被修补但缺少原始备份，拒绝继续；请重装 Grok Build 或先恢复官方连接")
	}

	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return err
	}
	manifest := grokBundleManifest{AppDir: appDir, Version: version, CreatedAt: time.Now()}
	if existing != nil {
		manifest = *existing
		manifest.AppDir = appDir
		manifest.Version = version
	}
	known := map[string]grokBundleFile{}
	for _, f := range manifest.Files {
		known[f.Rel] = f
	}
	// 先备份全部原文件（含 product.json），再逐个写入；失败回滚。
	productWasPatched := false
	for _, p := range pend {
		key := strings.TrimPrefix(p.rel, "out/")
		if sums[key] == vscodeChecksum(p.patched) && p.wasPatched {
			productWasPatched = true
		}
	}
	all := append([]pending{}, pend...)
	all = append(all, pending{"product.json", filepath.Join(appDir, "product.json"),
		productOrig, nil, 0, productWasPatched && allPatched})
	manifest.Files = nil
	for _, p := range all {
		backupName := strings.ReplaceAll(p.rel, "/", "__")
		if kf, ok := known[p.rel]; ok {
			if data, err := os.ReadFile(filepath.Join(backupDir, kf.Backup)); err == nil &&
				sha256Hex(data) == kf.SHA256 {
				manifest.Files = append(manifest.Files, kf) // 已有有效原始备份，不覆盖
				continue
			}
		}
		if err := writeFileAtomic(filepath.Join(backupDir, backupName), p.original, 0o600); err != nil {
			return fmt.Errorf("备份 Grok Build 客户端文件失败，已取消修补: %w", err)
		}
		manifest.Files = append(manifest.Files, grokBundleFile{
			Rel: p.rel, Backup: backupName, SHA256: sha256Hex(p.original),
			Replaced: p.replaced, WasPatched: p.wasPatched,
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
		if rerr := e.restoreGrokBundle(); rerr != nil {
			return fmt.Errorf("%w（回滚亦失败: %v，请点「恢复原样」或重装客户端）", err, rerr)
		}
		return err
	}
	for _, p := range pend {
		if p.replaced == 0 {
			continue
		}
		if err := writeFileAtomic(p.path, p.patched, 0o644); err != nil {
			return rollback(fmt.Errorf("修补 Grok Build 客户端文件 %s 失败，已回滚: %w", p.rel, err))
		}
	}
	// 同步 product.json 双文件校验和（必须成功，否则回滚报错）。
	changed := false
	for _, p := range pend {
		key := strings.TrimPrefix(p.rel, "out/")
		want := vscodeChecksum(p.patched)
		if sums[key] != want {
			sums[key] = want
			changed = true
		}
	}
	if changed {
		data, err := marshalJSON(product)
		if err != nil {
			return rollback(fmt.Errorf("生成 Grok Build product.json 失败，已回滚: %w", err))
		}
		if err := writeFileAtomic(filepath.Join(appDir, "product.json"), data, 0o644); err != nil {
			return rollback(fmt.Errorf("更新 Grok Build product.json 校验和失败，已回滚: %w", err))
		}
	}
	// 写后复读校验：双文件含本地地址、无官方残留、校验和与文件一致。
	if err := verifyGrokBundle(appDir, port); err != nil {
		return rollback(fmt.Errorf("Grok Build 客户端修补写后校验失败，已回滚: %w", err))
	}
	return nil
}

// verifyGrokBundle 复读双 workbench + product.json 校验和，任一
// 不符返回具体哪项未生效。
func verifyGrokBundle(appDir string, port int) error {
	_, sums, _, err := readGrokProductChecksums(appDir)
	if err != nil {
		return err
	}
	for _, rel := range grokWorkbenchFiles {
		data, err := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("%s 读取失败: %w", rel, err)
		}
		if !grokHasLocalBackend(data, port) {
			return fmt.Errorf("%s 未指向本地桥", rel)
		}
		if grokOfficialResidual.Match(data) {
			return fmt.Errorf("%s 仍含官方后端地址残留", rel)
		}
		key := strings.TrimPrefix(rel, "out/")
		if sums[key] != vscodeChecksum(data) {
			return fmt.Errorf("product.json 中 %s 校验和与文件不一致", key)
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
	anyWasPatched := false
	for _, f := range manifest.Files {
		data, err := os.ReadFile(filepath.Join(backupDir, f.Backup))
		if err != nil {
			return fmt.Errorf("读取 Grok Build 备份 %s 失败，未还原: %w", f.Rel, err)
		}
		if sha256Hex(data) != f.SHA256 {
			return fmt.Errorf("Grok Build 备份 %s 校验不一致，未还原", f.Rel)
		}
		if f.WasPatched {
			anyWasPatched = true
			data = reverseGrokBackendAddress(data)
		}
		target := filepath.Join(manifest.AppDir, filepath.FromSlash(f.Rel))
		if err := writeFileAtomic(target, data, 0o644); err != nil {
			return fmt.Errorf("还原 Grok Build 文件 %s 失败: %w", f.Rel, err)
		}
	}
	if anyWasPatched {
		// 备份时已是修补态：product.json 校验和按还原后文件重算。
		if product, sums, _, err := readGrokProductChecksums(manifest.AppDir); err == nil {
			for _, rel := range grokWorkbenchFiles {
				if data, err := os.ReadFile(filepath.Join(manifest.AppDir, filepath.FromSlash(rel))); err == nil {
					sums[strings.TrimPrefix(rel, "out/")] = vscodeChecksum(data)
				}
			}
			if data, err := marshalJSON(product); err == nil {
				_ = writeFileAtomic(filepath.Join(manifest.AppDir, "product.json"), data, 0o644)
			}
		}
	}
	_ = os.RemoveAll(backupDir)
	_ = os.Remove(manifestPath)
	return nil
}

// reverseGrokBackendAddress 本地桥地址反向替换回官方（无原始备份兜底）。
func reverseGrokBackendAddress(data []byte) []byte {
	local := fmt.Sprintf("127.0.0.1:%d", DefaultBridgePort)
	out := bytes.ReplaceAll(data, []byte(`http:\/\/`+local), []byte(`https:\/\/api2.cursor.sh`))
	out = bytes.ReplaceAll(out, []byte("http://"+local), []byte(grokOfficialBackend))
	out = bytes.ReplaceAll(out, []byte(`127\.0\.0\.1:`+strconv.Itoa(DefaultBridgePort)),
		[]byte(`api2\.cursor\.sh`))
	out = bytes.ReplaceAll(out, []byte(local), []byte("api2.cursor.sh"))
	return out
}

func (e *Engine) reverseGrokBundlePatch() error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return nil // 未安装桌面版，无需还原
	}
	for _, rel := range grokWorkbenchFiles {
		path := filepath.Join(appDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil || !grokHasLocalBackend(data, DefaultBridgePort) {
			continue
		}
		if err := writeFileAtomic(path, reverseGrokBackendAddress(data), 0o644); err != nil {
			return err
		}
	}
	// 反向替换后同步校验和，避免客户端校验失败。
	if product, sums, _, err := readGrokProductChecksums(appDir); err == nil {
		changed := false
		for _, rel := range grokWorkbenchFiles {
			if data, err := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(rel))); err == nil {
				key := strings.TrimPrefix(rel, "out/")
				if sums[key] != vscodeChecksum(data) {
					sums[key] = vscodeChecksum(data)
					changed = true
				}
			}
		}
		if changed {
			if data, err := marshalJSON(product); err == nil {
				_ = writeFileAtomic(filepath.Join(appDir, "product.json"), data, 0o644)
			}
		}
	}
	return nil
}

// ---- 用户 settings.json（disableHttp2 / proxySupport，JSONC）----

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

// stripJSONC 去掉 JSONC 注释与尾逗号（字符串内不处理），供解析。
func stripJSONC(data []byte) []byte {
	var out bytes.Buffer
	inStr, esc := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inStr {
			out.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out.WriteByte('\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++ // 落在 '/' 上，循环再 +1 跳过
		default:
			out.WriteByte(c)
		}
	}
	// 去尾逗号：,} 与 ,]（字符串内逗号已被上面的状态机原样保留，
	// 这里二次扫描同样要避开字符串）。
	b := out.Bytes()
	var out2 bytes.Buffer
	inStr, esc = false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out2.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out2.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue // 尾逗号丢弃
			}
		}
		out2.WriteByte(c)
	}
	return out2.Bytes()
}

// parseJSONCMap 解析 JSONC 对象（注释/尾逗号容忍）；失败返回错误，
// 调用方必须明确报错，禁止静默跳过 settings 策略。
func parseJSONCMap(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(stripJSONC(data)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

var grokJSONCValueRe = `(?:true|false|null|"(?:[^"\\]|\\.)*"|-?[0-9][0-9.eE+-]*)`

// setJSONCKey 定向文本编辑：已有键替换值、无键插入到首个 { 后，
// 保留注释与其它键原样。
func setJSONCKey(text, key, rawValue string) string {
	re := regexp.MustCompile(`("` + regexp.QuoteMeta(key) + `"\s*:\s*)` + grokJSONCValueRe)
	if re.MatchString(text) {
		return re.ReplaceAllString(text, "${1}"+rawValue)
	}
	idx := strings.Index(text, "{")
	if idx < 0 {
		return "{\n  \"" + key + "\": " + rawValue + "\n}\n"
	}
	rest := strings.TrimSpace(text[idx+1:])
	if strings.HasPrefix(rest, "}") {
		return text[:idx+1] + "\n  \"" + key + "\": " + rawValue + "\n" + text[idx+1:]
	}
	return text[:idx+1] + "\n  \"" + key + "\": " + rawValue + "," + text[idx+1:]
}

// removeJSONCKey 删除键及其逗号（尾随逗号优先，其次前置逗号）。
func removeJSONCKey(text, key string) string {
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(key) + `"\s*:\s*` + grokJSONCValueRe)
	loc := re.FindStringIndex(text)
	if loc == nil {
		return text
	}
	start, end := loc[0], loc[1]
	// 尾随逗号 + 其后空白换行一并删。
	j := end
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	if j < len(text) && text[j] == ',' {
		end = j + 1
		for end < len(text) && (text[end] == ' ' || text[end] == '\t' || text[end] == '\r' || text[end] == '\n') {
			end++
		}
		// 连同键前缩进一起删，避免留空行。
		for start > 0 && (text[start-1] == ' ' || text[start-1] == '\t') {
			start--
		}
		return text[:start] + text[end:]
	}
	// 无尾随逗号（最后一个键）：删前置逗号。
	j = start - 1
	for j >= 0 && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r' || text[j] == '\n') {
		j--
	}
	if j >= 0 && text[j] == ',' {
		return text[:j] + text[end:]
	}
	return text[:start] + text[end:]
}

func (e *Engine) patchGrokUserSettings(dbPath string) error {
	path := grokUserSettingsPath(dbPath)
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("读取 Grok Build 用户 settings.json 失败，未改动: %w", err)
	}
	if os.IsNotExist(err) {
		raw = []byte("{}\n")
	}
	m, err := parseJSONCMap(raw)
	if err != nil {
		return fmt.Errorf("Grok Build 用户 settings.json 解析失败（JSONC 损坏），未改动任何文件，请修复该文件后重试: %w", err)
	}
	snapPath := e.grokSettingsSnapshotPath()
	if _, err := os.Stat(snapPath); os.IsNotExist(err) {
		snap := grokSettingsSnapshot{Path: path, Values: map[string]any{}}
		for k := range grokSettingsPatch {
			snap.Values[k] = m[k] // 不存在时为 nil
		}
		data, err := json.MarshalIndent(snap, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFileAtomic(snapPath, append(data, '\n'), 0o600); err != nil {
			return fmt.Errorf("保存 Grok Build settings 快照失败，已取消修补: %w", err)
		}
	}
	text := string(raw)
	for k, v := range grokSettingsPatch {
		rawVal, _ := json.Marshal(v)
		text = setJSONCKey(text, k, string(rawVal))
	}
	if err := writeFileAtomic(path, []byte(text), 0o600); err != nil {
		return fmt.Errorf("写入 Grok Build 用户 settings.json 失败: %w", err)
	}
	// 写后复读校验。
	back, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("复读 Grok Build 用户 settings.json 失败: %w", err)
	}
	bm, err := parseJSONCMap(back)
	if err != nil {
		return fmt.Errorf("Grok Build 用户 settings.json 写后解析失败: %w", err)
	}
	for k, v := range grokSettingsPatch {
		if fmt.Sprintf("%v", bm[k]) != fmt.Sprintf("%v", v) {
			return fmt.Errorf("Grok Build 用户 settings.json 中 %s 写后校验未生效", k)
		}
	}
	return nil
}

func (e *Engine) restoreGrokUserSettings() error {
	snapPath := e.grokSettingsSnapshotPath()
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var snap grokSettingsSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return fmt.Errorf("Grok Build settings 快照损坏，未改动: %w", err)
	}
	cur, err := os.ReadFile(snap.Path)
	if err != nil {
		if os.IsNotExist(err) {
			_ = os.Remove(snapPath)
			return nil
		}
		return err
	}
	if _, err := parseJSONCMap(cur); err != nil {
		return fmt.Errorf("Grok Build 用户 settings.json 解析失败，未还原该文件: %w", err)
	}
	text := string(cur)
	for k, v := range snap.Values {
		if v == nil {
			text = removeJSONCKey(text, k)
		} else {
			rawVal, _ := json.Marshal(v)
			text = setJSONCKey(text, k, string(rawVal))
		}
	}
	if err := writeFileAtomic(snap.Path, []byte(text), 0o600); err != nil {
		return err
	}
	_ = os.Remove(snapPath)
	return nil
}

// ---- 私有推理 TOML（3.34+ 辅助策略，失败明确报错）----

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
	path := e.grokPrivateInferencePath()
	if err := writeFileAtomic(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("写入 Grok Build 私有推理 TOML 失败: %w", err)
	}
	back, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(back), grokLocalBackend(port)+"/v1") {
		return fmt.Errorf("Grok Build 私有推理 TOML 写后校验未生效")
	}
	return nil
}

// ---- 桌面状态（严格判定 + 逐项未生效说明）----

// GrokDesktopStatus 桌面版导向状态。Patched 严格判定：双 workbench
// 含本地地址且无官方残留 + product.json 校验和一致 + state 后端
// 同指本地 + settings/TOML 生效，全部成立才为 true；否则 Issues
// 逐项列明哪项未生效。客户端本地拦截（「已切换到其他服务器」）
// 无法程序化检测：patched=true 但桥零请求时界面提示恢复原样路径。
type GrokDesktopStatus struct {
	Installed     bool     `json:"installed"`
	Version       string   `json:"version"`
	Strategy      string   `json:"strategy"`
	Patched       bool     `json:"patched"`
	Backend       string   `json:"backend"`
	LastRequestAt string   `json:"lastRequestAt"`
	Issues        []string `json:"issues"`
	Message       string   `json:"message"`
}

func (e *Engine) GrokDesktopStatus() GrokDesktopStatus {
	st := GrokDesktopStatus{Issues: []string{}}
	inst, found := e.resolveGrokInstall()
	st.Installed = found
	if inst.HasApp {
		st.Version = grokClientVersion(inst.AppDir)
	}
	st.Strategy = grokStrategy(st.Version)
	local := grokLocalBackend(DefaultBridgePort)
	attempted := false
	if _, err := os.Stat(e.grokBundleManifestPath()); err == nil {
		attempted = true
	}
	// 双 workbench + 校验和。
	if inst.HasApp {
		_, sums, _, sumsErr := readGrokProductChecksums(inst.AppDir)
		if sumsErr != nil {
			st.Issues = append(st.Issues, "product.json 校验和表不可用")
		}
		for _, rel := range grokWorkbenchFiles {
			name := filepath.Base(rel)
			data, err := os.ReadFile(filepath.Join(inst.AppDir, filepath.FromSlash(rel)))
			if err != nil {
				st.Issues = append(st.Issues, name+" 缺失或不可读")
				continue
			}
			if grokHasLocalBackend(data, DefaultBridgePort) {
				attempted = true
			} else {
				st.Issues = append(st.Issues, name+" 未指向本地桥")
			}
			if grokOfficialResidual.Match(data) {
				st.Issues = append(st.Issues, name+" 仍含官方后端地址残留")
			}
			if sumsErr == nil {
				key := strings.TrimPrefix(rel, "out/")
				if sums[key] != vscodeChecksum(data) {
					st.Issues = append(st.Issues, "product.json 中 "+name+" 校验和不一致")
				}
			}
		}
	} else if found {
		st.Issues = append(st.Issues, "未找到客户端安装目录（resources/app）")
	}
	if inst.HasApp {
		st.Issues = append(st.Issues, grokGateIssues(inst.AppDir, st.Version)...)
	}
	// state 后端 + settings。
	if inst.HasDB {
		if db, err := openGrokStateDB(inst.DBPath); err == nil {
			var v []byte
			if err := db.QueryRow(`SELECT value FROM ItemTable WHERE key=?`,
				"cursorAuth/storedServerBackendUrl").Scan(&v); err == nil {
				st.Backend = string(v)
			}
			db.Close()
		}
		if st.Backend == local {
			attempted = true
		} else {
			st.Issues = append(st.Issues, "state 后端地址未指向本地桥")
		}
		if text, ok := readGrokStateText(inst.DBPath, grokApplicationUserKey); ok {
			if present, patched := grokApplicationUserRoutesState(text, local); present && !patched {
				st.Issues = append(st.Issues, "state cursorCreds 路由未全部指向本地桥")
			} else if present {
				attempted = true
			}
		}
		if text, ok := readGrokStateText(inst.DBPath, grokServerConfigKey); ok &&
			grokOfficialResidual.Match([]byte(text)) {
			st.Issues = append(st.Issues, "state serverConfig 仍含官方后端地址")
		}
		settingsRaw, err := os.ReadFile(grokUserSettingsPath(inst.DBPath))
		sm, perr := parseJSONCMap(settingsRaw)
		if err != nil || perr != nil || sm["cursor.general.disableHttp2"] != true ||
			sm["http.proxySupport"] != "on" {
			st.Issues = append(st.Issues, "用户 settings.json 的 disableHttp2/proxySupport 未生效")
		}
	} else if found {
		st.Issues = append(st.Issues, "未找到客户端状态库（state.vscdb）")
	}
	// 私有推理 TOML。
	if data, err := os.ReadFile(e.grokPrivateInferencePath()); err != nil ||
		!strings.Contains(string(data), local+"/v1") {
		st.Issues = append(st.Issues, "私有推理 TOML 未指向本地桥")
	}
	if e.bridge != nil {
		if t := e.bridge.lastRequestAt(); !t.IsZero() {
			st.LastRequestAt = t.Format(time.RFC3339)
		}
	}
	st.Patched = st.Installed && len(st.Issues) == 0
	switch {
	case !st.Installed:
		st.Issues = []string{}
		st.Message = "未检测到 Grok Build 桌面版，终端版配置不受影响"
	case st.Patched && st.LastRequestAt == "":
		st.Message = "已修补指向本地桥（双 workbench、校验和、state、settings 均已校验）；重启 Grok Build 后选模型对话。若出现「已切换到其他服务器」拦截，请完全退出 Grok Build 后点「恢复原样」回到官方，再重新一键配置"
	case st.Patched:
		st.Message = "已接入本地桥（桥已收到客户端请求）"
	case attempted:
		st.Message = "修补未完全生效：" + strings.Join(st.Issues, "；") +
			"。请重新一键配置；仍失败请完全退出 Grok Build 后点「恢复原样」回到官方"
	default:
		st.Issues = []string{}
		st.Message = "桌面版为官方直连；一键配置将修补指向本地桥（先备份，可恢复原样）"
	}
	return st
}

// ---- 启动客户端（带 env，私有推理 TOML 靠 env 指路）----

// grokLaunchCommand 构造启动命令：≤3.33 带 --test-backend-url 与
// MOLTEN_GLASS_BACKEND_URL；3.34+ 参数被忽略，只带私有推理环境。
// 二进制名按安装对象同名优先（Grok Build 对象先找 Grok Build）。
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
	names := []string{"Cursor", "Grok Build"}
	if strings.Contains(appDir, "Grok Build") {
		names = []string{"Grok Build", "Cursor"}
	}
	switch goos {
	case "darwin":
		// appDir = .../Contents/Resources/app -> .../Contents/MacOS/<bin>
		macOS := filepath.Join(filepath.Dir(filepath.Dir(appDir)), "MacOS")
		for _, name := range names {
			p := filepath.Join(macOS, name)
			if _, err := os.Stat(p); err == nil {
				return p, args, env
			}
		}
		return filepath.Join(macOS, names[0]), args, env
	case "windows":
		root := filepath.Dir(filepath.Dir(appDir)) // resources/app -> 安装根
		for _, name := range names {
			p := filepath.Join(root, name+".exe")
			if _, err := os.Stat(p); err == nil {
				return p, args, env
			}
		}
		return filepath.Join(root, names[0]+".exe"), args, env
	default:
		if names[0] == "Grok Build" {
			return "grok-build", args, env
		}
		return "cursor", args, env
	}
}

// LaunchGrokBuild 以本地桥导向启动桌面客户端（桥需已启动）。
// 直接启动二进制并带 env（open -a 不传 env，私有推理 TOML
// 永远不会被读，是 2026-12-28 拦截根因之一）。
func (e *Engine) LaunchGrokBuild() error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return err
	}
	s, _ := e.LoadSettings()
	if _, err := os.Stat(e.grokPrivateInferencePath()); err != nil {
		if werr := e.writeGrokPrivateInference(DefaultBridgePort, s.Model); werr != nil {
			return werr
		}
	}
	name, args, env := grokLaunchCommand(runtime.GOOS, appDir, DefaultBridgePort,
		s.BridgeToken, e.grokPrivateInferencePath(), grokClientVersion(appDir))
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	return cmd.Start()
}
