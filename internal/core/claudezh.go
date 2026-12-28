// Claude Desktop lightweight Chinese localization (tools section).
// 轻量补丁：中文翻译 JSON 写入资源目录 + 前端语言白名单加 zh-CN +
// config locale=zh-CN；新版 ion-dist.asar 布局解包修补后重打包并同步
// Electron 完整性哈希、macOS ad-hoc 重签名。一键应用/一键还原，
// 写前备份，运行中拒绝并提示退出，官方升级覆盖后可重跑。
//
// 翻译资源来自 javaht/claude-desktop-zh-cn（MIT 许可证，与本项目 MIT 兼容）：运行时从其仓库下发并缓存到本机，
// 署名与许可证文本随缓存保存（THIRD-PARTY-NOTICE.txt），不复制其代码。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// ClaudeZhStatus 是汉化工具状态。
type ClaudeZhStatus struct {
	Installed bool `json:"installed"`
	Applied   bool `json:"applied"`
	Running   bool `json:"running"`
	// NeedsAppManagement：macOS 未授予「应用管理」权限，界面显示跳转按钮。
	NeedsAppManagement bool   `json:"needsAppManagement"`
	Message            string `json:"message"`
}

// 翻译资源下发地址（MIT 项目 javaht/claude-desktop-zh-cn 的 resources/）。
// 可用环境变量 TOKEN_HELPER_CLAUDE_ZH_BASE 覆盖（自建镜像/测试）。
var ClaudeZhResourceBase = "https://raw.githubusercontent.com/javaht/claude-desktop-zh-cn/main/resources"

const claudeZhNotice = `Claude Desktop Chinese translation resources
Source: https://github.com/javaht/claude-desktop-zh-cn (resources/)
License: MIT License. Copyright (c) javaht and contributors.
Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files, to deal in the Software
without restriction, including without limitation the rights to use, copy,
modify, merge, publish, distribute, sublicense, and/or sell copies, subject to
including the above copyright notice and this permission notice in all copies.
THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.
`

// claudeZhResourcesDir 定位 Claude 桌面端资源目录（测试可注入）。
func (e *Engine) claudeZhResourcesDir() string {
	if e.ClaudeZhResourcesDir != "" {
		return e.ClaudeZhResourcesDir
	}
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"/Applications/Claude.app/Contents/Resources",
			filepath.Join(e.HomeDir, "Applications", "Claude.app", "Contents", "Resources")}
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			candidates = append(candidates,
				filepath.Join(local, "Programs", "claude-desktop", "resources"),
				filepath.Join(local, "AnthropicClaude", "resources"))
		}
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			candidates = append(candidates, filepath.Join(pf, "Claude Desktop", "resources"),
				filepath.Join(pf, "Claude", "resources"))
		}
	default:
		candidates = []string{"/opt/Claude/resources", "/usr/lib/claude/resources",
			"/usr/share/claude/resources"}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

// claudeZhConfigPath 是用户 config.json（locale 所在）。
func (e *Engine) claudeZhConfigPath() string {
	mainDir, _ := e.claudeDesktopDirs()
	return filepath.Join(mainDir, "config.json")
}

// claudeZhLog 汉化操作日志（失败原因落盘，界面同时明确报错，禁止静默）。
func (e *Engine) claudeZhLog(format string, args ...any) {
	dir := filepath.Join(e.AppDir, "logs")
	_ = os.MkdirAll(dir, 0o700)
	f, err := os.OpenFile(filepath.Join(dir, "claude-zh.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s "+format+"\n", append([]any{time.Now().Format("2006-01-02 15:04:05")}, args...)...)
}

func (e *Engine) claudeZhBackupDir() string {
	return filepath.Join(e.BackupDir(), "claude-desktop-zh")
}

// claudeDesktopRunning 探测 Claude 桌面端是否运行中（测试可注入）。
func (e *Engine) claudeDesktopRunning() bool {
	if e.ClaudeRunningOverride != nil {
		return *e.ClaudeRunningOverride
	}
	var out []byte
	var err error
	if runtime.GOOS == "windows" {
		out, err = exec.Command("tasklist", "/FI", "IMAGENAME eq Claude.exe").Output()
		return err == nil && strings.Contains(string(out), "Claude.exe")
	}
	out, err = exec.Command("pgrep", "-f", "Claude\\.app/Contents/MacOS/Claude|claude-desktop|/opt/Claude/").Output()
	return err == nil && len(strings.TrimSpace(string(out))) > 0
}

// ClaudeZhStatus 查询汉化状态。
func (e *Engine) ClaudeZhStatus() ClaudeZhStatus {
	res := e.claudeZhResourcesDir()
	st := ClaudeZhStatus{Installed: res != "", Running: e.claudeDesktopRunning()}
	if !st.Installed {
		st.Message = "未检测到 Claude 桌面端，安装后回来点一键汉化"
		return st
	}
	if layout := claudeZhLayout(res); layout == "asar" {
		applied, detail := claudeZhAsarApplied(res)
		locale := ""
		if m, err := readJSONMap(e.claudeZhConfigPath()); err == nil {
			locale, _ = m["locale"].(string)
		}
		st.Applied = applied && locale == "zh-CN"
		if st.Applied {
			st.Message = "已汉化（ion-dist.asar 内中文资源+白名单+中文语言均已确认）。Claude 升级后若变回英文，重新点一键汉化即可"
		} else {
			st.Message = "新版 Claude 前端为 ion-dist.asar 布局，未汉化（" + detail + "）。点一键汉化自动解包修补重打包（自动退出并重开 Claude）"
		}
		return st
	}
	_, zhErr := os.Stat(filepath.Join(res, "ion-dist", "i18n", "zh-CN.json"))
	locale := ""
	if m, err := readJSONMap(e.claudeZhConfigPath()); err == nil {
		locale, _ = m["locale"].(string)
	}
	whitelisted := e.claudeZhWhitelisted(res)
	enMerged := claudeZhEnMerged(res)
	st.Applied = (zhErr == nil && locale == "zh-CN" && whitelisted) || enMerged
	switch {
	case st.Applied:
		st.Message = "已汉化（中文资源+语言白名单+中文语言均已确认）。Claude 升级后若变回英文，重新点一键汉化即可"
	case zhErr == nil && locale == "zh-CN" && !whitelisted:
		st.Message = "中文资源已写入但白名单未生效，点「重新汉化」自动补齐并把中文合并进 en-US 兜底（会自动退出并重开 Claude）"
	case zhErr == nil:
		st.Message = "中文资源已写入但语言未切换为中文，点「重新汉化」自动完成"
	default:
		st.Message = "未汉化。点一键汉化自动完成（自动退出并重开 Claude）"
	}
	return st
}

// claudeZhEnMerged en-US.json 是否已合并中文（good9527 式兜底：白名单/
// locale 任一失效时界面仍显示中文）。抽样检测汉字即可。
func claudeZhEnMerged(res string) bool {
	data, err := os.ReadFile(filepath.Join(res, "ion-dist", "i18n", "en-US.json"))
	if err != nil {
		return false
	}
	for _, r := range string(data) {
		if r >= '\u4e00' && r <= '\u9fff' {
			return true
		}
	}
	return false
}

// claudeZhLayout 前端布局：dir=ion-dist 目录（轻量补丁可写）；
// asar=Claude 4.29+ 的 ion-dist.asar（目录不存在或只是旧版残留/我们误建，
// 前端实际从 asar 加载，写目录不会生效）；unknown=两者都没有。
func claudeZhLayout(res string) string {
	_, asarErr := os.Stat(filepath.Join(res, "ion-dist.asar"))
	_, enErr := os.Stat(filepath.Join(res, "ion-dist", "i18n", "en-US.json"))
	switch {
	case asarErr == nil:
		return "asar"
	case enErr == nil:
		return "dir"
	default:
		return "unknown"
	}
}

// OpenAppManagementSettings 打开 macOS「隐私与安全性→应用管理」设置页。
// TCC 拒绝后系统不再自动弹窗，只能引导用户手动开启 token-helper。
func (e *Engine) OpenAppManagementSettings() error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("仅 macOS 需要应用管理权限")
	}
	return exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_AppBundles").Start()
}

func (e *Engine) fetchClaudeZhResource(ctx context.Context, name string) ([]byte, error) {
	base := ClaudeZhResourceBase
	if v := os.Getenv("TOKEN_HELPER_CLAUDE_ZH_BASE"); v != "" {
		base = strings.TrimRight(v, "/")
	}
	// 本机缓存：下发成功后缓存，离线可重跑；缓存带署名文件。
	cacheDir := filepath.Join(e.AppDir, "claude-zh-resources")
	cachePath := filepath.Join(cacheDir, name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if data, rerr := os.ReadFile(cachePath); rerr == nil {
			return data, nil
		}
		return nil, fmt.Errorf("下载中文翻译资源失败（%s）：%v。请检查网络（需访问 raw.githubusercontent.com）后重试", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if data, rerr := os.ReadFile(cachePath); rerr == nil {
			return data, nil
		}
		return nil, fmt.Errorf("下载中文翻译资源失败（%s，HTTP %d）", name, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("中文翻译资源 %s 不是有效 JSON，已中止", name)
	}
	_ = os.MkdirAll(cacheDir, 0o700)
	_ = writeFileAtomic(cachePath, data, 0o600)
	_ = writeFileAtomic(filepath.Join(cacheDir, "THIRD-PARTY-NOTICE.txt"), []byte(claudeZhNotice), 0o600)
	return data, nil
}

// mergeZhWithEn 以 en-US 为底合并中文翻译：新版本新增未译 key 回退英文。
func mergeZhWithEn(enPath string, zh []byte) []byte {
	var zhMap map[string]any
	if err := json.Unmarshal(zh, &zhMap); err != nil {
		return zh
	}
	enData, err := os.ReadFile(enPath)
	if err != nil {
		return zh
	}
	var enMap map[string]any
	if err := json.Unmarshal(enData, &enMap); err != nil {
		return zh
	}
	for k, v := range enMap {
		if _, ok := zhMap[k]; !ok {
			zhMap[k] = v
		}
	}
	out, err := json.Marshal(zhMap)
	if err != nil {
		return zh
	}
	return out
}

type claudeZhManifest struct {
	Files []struct {
		Path       string `json:"path"`
		Existed    bool   `json:"existed"`
		BackupFile string `json:"backupFile,omitempty"`
	} `json:"files"`
	PrevLocale string          `json:"prevLocale"`
	Slots      []frameworkSlot `json:"slots,omitempty"`
}

// backupClaudeZhFile 首次修改前备份（已有清单不覆盖原始快照）。
func (e *Engine) claudeZhManifest() (*claudeZhManifest, error) {
	p := filepath.Join(e.claudeZhBackupDir(), "manifest.json")
	data, err := os.ReadFile(p)
	if err == nil {
		var m claudeZhManifest
		if json.Unmarshal(data, &m) == nil {
			return &m, nil
		}
	}
	return &claudeZhManifest{}, nil
}

func (e *Engine) saveClaudeZhManifest(m *claudeZhManifest) error {
	dir := e.claudeZhBackupDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	return writeFileAtomic(filepath.Join(dir, "manifest.json"), raw, 0o600)
}

func (e *Engine) backupClaudeZh(m *claudeZhManifest, path string) error {
	for _, f := range m.Files {
		if f.Path == path {
			return nil
		}
	}
	entry := struct {
		Path       string `json:"path"`
		Existed    bool   `json:"existed"`
		BackupFile string `json:"backupFile,omitempty"`
	}{Path: path}
	if data, err := os.ReadFile(path); err == nil {
		entry.Existed = true
		entry.BackupFile = fmt.Sprintf("original-%d-%s", len(m.Files), filepath.Base(path))
		if err := os.MkdirAll(e.claudeZhBackupDir(), 0o700); err != nil {
			return err
		}
		if err := writeFileAtomic(filepath.Join(e.claudeZhBackupDir(), entry.BackupFile), data, 0o600); err != nil {
			return err
		}
	}
	m.Files = append(m.Files, entry)
	return nil
}

// 语言代码含数字（如 es-419），旧正则 [a-zA-Z-] 漏匹配导致真机白名单
// 修补未命中（2026-12-28 日志）。引号兼容双引号/单引号。
var langListRe = regexp.MustCompile(`\[\s*"(?:en-US|en)"(?:\s*,\s*"[a-zA-Z0-9-]{2,10}"){2,}\s*\]|\[\s*'(?:en-US|en)'(?:\s*,\s*'[a-zA-Z0-9-]{2,10}'){2,}\s*\]`)

// claudeZhBundleFiles 递归收集前端 bundle JS（ion-dist/assets 等子目录）。
func claudeZhBundleFiles(resDir string) []string {
	var files []string
	root := filepath.Join(resDir, "ion-dist")
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "i18n" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".js") {
			if info, ierr := d.Info(); ierr == nil && info.Size() <= 64<<20 {
				files = append(files, path)
			}
		}
		return nil
	})
	return files
}

var langArrayWithZhRe = regexp.MustCompile(`\[\s*"(?:en-US|en|zh-CN)"(?:\s*,\s*"[a-zA-Z0-9-]{2,10}")*\s*,\s*"zh-CN"\s*\]|\[\s*'(?:en-US|en|zh-CN)'(?:\s*,\s*'[a-zA-Z0-9-]{2,10}')*\s*,\s*'zh-CN'\s*\]`)

// claudeZhWhitelisted 语言白名单数组里是否真有 zh-CN（文件里别处出现
// "zh-CN" 字符串不算，避免假阳性）。
func (e *Engine) claudeZhWhitelisted(resDir string) bool {
	for _, p := range claudeZhBundleFiles(resDir) {
		data, err := os.ReadFile(p)
		if err == nil && langArrayWithZhRe.Match(data) {
			return true
		}
	}
	return false
}

// patchLanguageWhitelist 递归修补所有含语言数组的 bundle，把 zh-CN 加入
// 白名单（同一文件多处数组全部修补）。找不到返回空，调用方明确报错。
func (e *Engine) patchLanguageWhitelist(m *claudeZhManifest, resDir string) (string, error) {
	files := claudeZhBundleFiles(resDir)
	e.claudeZhLog("whitelist scan: %d bundle files under ion-dist", len(files))
	patchedAny := ""
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := string(data)
		if langArrayWithZhRe.MatchString(s) {
			e.claudeZhLog("whitelist already contains zh-CN: %s", p)
			patchedAny = p
			continue
		}
		locs := langListRe.FindAllStringIndex(s, -1)
		if locs == nil {
			continue
		}
		var b strings.Builder
		last := 0
		for _, loc := range locs {
			list := s[loc[0]:loc[1]]
			quote := `"`
			if strings.Contains(list, "'") {
				quote = "'"
			}
			b.WriteString(s[last:loc[0]])
			b.WriteString(strings.TrimSuffix(strings.TrimRight(list, " \t"), "]") + "," + quote + "zh-CN" + quote + "]")
			last = loc[1]
		}
		b.WriteString(s[last:])
		if m != nil {
			if err := e.backupClaudeZh(m, p); err != nil {
				return "", err
			}
		}
		if err := writeFileAtomic(p, []byte(b.String()), 0o644); err != nil {
			return "", fmt.Errorf("写入语言白名单失败（%s）：%v。若弹出 macOS「应用管理」权限弹窗，请允许 token-helper 更新其他应用程序后重试；没弹窗请点「打开应用管理设置」手动开启", p, err)
		}
		e.claudeZhLog("whitelist patched %s (%d language arrays)", p, len(locs))
		patchedAny = p
	}
	if patchedAny == "" {
		e.claudeZhLog("whitelist NOT patched: no language array matched in %d bundle files", len(files))
	}
	return patchedAny, nil
}

// quitClaudeDesktop 自动完全退出 Claude（零手动：汉化前自动关、汉化后自动重开）。
// macOS 用 AppleScript 优雅退出（可能弹系统授权/协议弹窗，用户确认后继续；
// 未确认/超时则明确报错，界面可重试重新触发）。
func (e *Engine) quitClaudeDesktop() error {
	if e.ClaudeRunningOverride != nil {
		*e.ClaudeRunningOverride = false
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("osascript", "-e", `tell application "Claude" to quit`)
	case "windows":
		cmd = exec.Command("taskkill", "/IM", "Claude.exe")
	default:
		cmd = exec.Command("pkill", "-f", "/opt/Claude/")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("自动退出 Claude 失败：%v %s。若刚才弹出了系统授权/协议弹窗，请点允许/同意后点重试", err, strings.TrimSpace(string(out)))
	}
	for i := 0; i < 50; i++ {
		if !e.claudeDesktopRunning() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("Claude 未能自动退出（可能有未确认的系统弹窗或未保存内容），请处理弹窗后点重试")
}

func (e *Engine) reopenClaudeDesktop() {
	if e.ClaudeRunningOverride != nil {
		return
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", "-a", "Claude").Start()
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			_ = exec.Command(filepath.Join(local, "Programs", "claude-desktop", "Claude.exe")).Start()
		}
	default:
		_ = exec.Command("/opt/Claude/claude-desktop").Start()
	}
}

// claudeZhVerify 逐项校验并写日志，返回未通过项（空=全部通过）。
func claudeZhAsarApplied(res string) (bool, string) {
	arc, err := readAsar(filepath.Join(res, "ion-dist.asar"))
	if err != nil {
		return false, "asar 读取失败"
	}
	zh := arc.entry("i18n/zh-CN.json") != nil
	whitelisted := false
	for rel := range arc.entries() {
		if strings.HasSuffix(rel, ".js") {
			if data := arc.entry(rel); data != nil && langArrayWithZhRe.Match(data) {
				whitelisted = true
			}
		}
	}
	detail := fmt.Sprintf("中文资源=%v 白名单=%v en合并=%v", zh, whitelisted, claudeZhAsarEnMerged(res))
	return (zh && whitelisted) || claudeZhAsarEnMerged(res), detail
}

func claudeZhAsarEnMerged(res string) bool {
	arc, err := readAsar(filepath.Join(res, "ion-dist.asar"))
	if err != nil {
		return false
	}
	for _, r := range string(arc.entry("i18n/en-US.json")) {
		if r >= '\u4e00' && r <= '\u9fff' {
			return true
		}
	}
	return false
}

func (e *Engine) claudeZhVerify(res string) []string {
	if claudeZhLayout(res) == "asar" {
		var failed []string
		applied, detail := claudeZhAsarApplied(res)
		e.claudeZhLog("verify asar: %s", detail)
		if !applied {
			failed = append(failed, "asar 内中文资源/白名单（"+detail+"）")
		}
		locale := ""
		if m, err := readJSONMap(e.claudeZhConfigPath()); err == nil {
			locale, _ = m["locale"].(string)
		}
		if locale != "zh-CN" {
			failed = append(failed, "config locale=zh-CN（实际 "+locale+"）")
		}
		if _, err := os.Stat(filepath.Join(res, "zh-CN.json")); err != nil {
			failed = append(failed, "桌面中文资源 zh-CN.json")
		}
		return failed
	}
	var failed []string
	check := func(name string, ok bool) {
		e.claudeZhLog("verify %s: %v", name, ok)
		if !ok {
			failed = append(failed, name)
		}
	}
	_, err := os.Stat(filepath.Join(res, "ion-dist", "i18n", "zh-CN.json"))
	check("前端中文资源 ion-dist/i18n/zh-CN.json", err == nil)
	_, err = os.Stat(filepath.Join(res, "zh-CN.json"))
	check("桌面中文资源 zh-CN.json", err == nil)
	locale := ""
	if m, rerr := readJSONMap(e.claudeZhConfigPath()); rerr == nil {
		locale, _ = m["locale"].(string)
	}
	check("config locale=zh-CN（实际 "+locale+"）", locale == "zh-CN")
	check("前端语言白名单含 zh-CN", e.claudeZhWhitelisted(res))
	check("en-US 已合并中文兜底", claudeZhEnMerged(res))
	return failed
}

// ApplyClaudeZh 一键汉化（轻量补丁）。
func (e *Engine) ApplyClaudeZh(ctx context.Context) (result *ApplyResult, err error) {
	defer func() {
		if err != nil {
			e.claudeZhLog("apply failed: %v", err)
		} else {
			e.claudeZhLog("apply ok")
		}
	}()
	res := e.claudeZhResourcesDir()
	e.claudeZhLog("apply start resources=%q running=%v", res, e.claudeDesktopRunning())
	if res == "" {
		return nil, fmt.Errorf("未检测到 Claude 桌面端（/Applications/Claude.app 不存在），请先安装官方客户端")
	}
	layout := claudeZhLayout(res)
	if layout == "unknown" {
		return nil, fmt.Errorf("未找到 Claude 前端资源（ion-dist 目录与 ion-dist.asar 都不存在），汉化未生效。请把 Claude 版本与日志 ~/.token-helper/logs/claude-zh.log 发回排查")
	}
	// 权限预检放在退出 Claude 之前：macOS「应用管理」未授权时写入直接
	// operation not permitted 且系统不再弹窗（TCC 已拒绝），必须引导手动开启。
	probeDirs := []string{res}
	if layout == "dir" {
		probeDirs = append(probeDirs, filepath.Join(res, "ion-dist", "i18n"))
	}
	for _, dir := range probeDirs {
		probe := filepath.Join(dir, ".token-helper-write-probe")
		if werr := os.WriteFile(probe, []byte("ok"), 0o644); werr != nil {
			e.claudeZhLog("permission probe failed dir=%s err=%v", dir, werr)
			if runtime.GOOS == "darwin" {
				return nil, fmt.Errorf("macOS 未授予「应用管理」权限，无法修改 Claude 应用（%v）。点下方「打开应用管理设置」，在「隐私与安全性→应用管理」里开启 token-helper 后点重试汉化", werr)
			}
			return nil, fmt.Errorf("没有写入 Claude 资源目录的权限（%s）：%v", dir, werr)
		}
		_ = os.Remove(probe)
	}
	wasRunning := e.claudeDesktopRunning()
	if wasRunning {
		e.claudeZhLog("auto-quit Claude before apply")
		if qerr := e.quitClaudeDesktop(); qerr != nil {
			return nil, qerr
		}
		defer func() {
			if err == nil {
				e.reopenClaudeDesktop()
				e.claudeZhLog("auto-reopen Claude after apply")
			}
		}()
	}
	// 汉化前另存一个带时间戳的备份版本（可追溯、可恢复任意一版）。
	if err := e.snapshotBeforeChange("claude-desktop-zh", "localize"); err != nil {
		return nil, fmt.Errorf("汉化前备份当前状态失败，已取消汉化: %w", err)
	}
	frontend, ferr := e.fetchClaudeZhResource(ctx, "frontend-zh-CN.json")
	if ferr != nil {
		return nil, ferr
	}
	desktop, derr := e.fetchClaudeZhResource(ctx, "desktop-zh-CN.json")
	if derr != nil {
		return nil, derr
	}
	m, _ := e.claudeZhManifest()
	// asar 布局：解包到临时目录按目录布局修补，最后重打包替换。
	patchRes := res
	var asarUnpacked, asarExecutable map[string]bool
	var oldAsarHash string
	if layout == "asar" {
		asarPath := filepath.Join(res, "ion-dist.asar")
		arc, aerr := readAsar(asarPath)
		if aerr != nil {
			return nil, fmt.Errorf("读取 ion-dist.asar 失败，汉化未生效：%w", aerr)
		}
		oldAsarHash = arc.headerHash()
		tmp, terr := os.MkdirTemp(e.AppDir, "claude-zh-asar-*")
		if terr != nil {
			return nil, terr
		}
		defer os.RemoveAll(tmp)
		patchRes = tmp
		u, x, xerr := extractAsar(asarPath, filepath.Join(tmp, "ion-dist"))
		if xerr != nil {
			return nil, fmt.Errorf("解包 ion-dist.asar 失败，汉化未生效：%w", xerr)
		}
		asarUnpacked, asarExecutable = u, x
		e.claudeZhLog("asar extracted: %d entries, %d unpacked", len(arc.entries()), len(u))
	}
	i18nDir := filepath.Join(patchRes, "ion-dist", "i18n")
	frontendMerged := mergeZhWithEn(filepath.Join(i18nDir, "en-US.json"), frontend)
	desktopMerged := mergeZhWithEn(filepath.Join(res, "en-US.json"), desktop)
	targets := []struct {
		path string
		data []byte
	}{
		{filepath.Join(i18nDir, "zh-CN.json"), frontendMerged},
		{filepath.Join(res, "zh-CN.json"), desktopMerged},
		// 兜底（参考 good9527 公开行为）：中文合并进 en-US，白名单/locale
		// 任一未生效界面仍中文；原 en-US 已备份，还原逐字恢复。
		{filepath.Join(i18nDir, "en-US.json"), frontendMerged},
		{filepath.Join(res, "en-US.json"), desktopMerged},
	}
	if dyn := filepath.Join(i18nDir, "dynamic", "en-US.json"); func() bool { _, err := os.Stat(dyn); return err == nil }() {
		targets = append(targets, struct {
			path string
			data []byte
		}{dyn, mergeZhWithEn(dyn, frontend)})
	}
	for _, t := range targets {
		if strings.HasPrefix(t.path, patchRes) && patchRes != res {
			// 临时解包目录文件不入清单，原始 asar 整体备份即可还原。
		} else if err := e.backupClaudeZh(m, t.path); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
			return nil, err
		}
		if err := writeFileAtomic(t.path, t.data, 0o644); err != nil {
			return nil, fmt.Errorf("写入中文资源失败（可能需要管理员权限）: %w", err)
		}
	}
	whitelistManifest := m
	if layout == "asar" {
		whitelistManifest = nil
	}
	whitelistFile, werr := e.patchLanguageWhitelist(whitelistManifest, patchRes)
	if werr != nil {
		return nil, werr
	}
	// config locale=zh-CN（合并保留其他设置）
	cfgPath := e.claudeZhConfigPath()
	cfg, _ := readJSONMap(cfgPath)
	if cfg == nil {
		cfg = map[string]any{}
	}
	if m.PrevLocale == "" {
		if prev, _ := cfg["locale"].(string); prev != "" && prev != "zh-CN" {
			m.PrevLocale = prev
		}
	}
	if err := e.backupClaudeZh(m, cfgPath); err != nil {
		return nil, err
	}
	cfg["locale"] = "zh-CN"
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(cfgPath, raw, 0o600); err != nil {
		return nil, err
	}
	// 3P profile 同样设 locale（第三方 API 模式读那边）
	_, p3Dir := e.claudeDesktopDirs()
	p3CfgPath := filepath.Join(p3Dir, "config.json")
	if _, serr := os.Stat(p3Dir); serr == nil {
		p3Cfg, _ := readJSONMap(p3CfgPath)
		if p3Cfg == nil {
			p3Cfg = map[string]any{}
		}
		if err := e.backupClaudeZh(m, p3CfgPath); err == nil {
			p3Cfg["locale"] = "zh-CN"
			p3Raw, _ := json.MarshalIndent(p3Cfg, "", "  ")
			_ = writeFileAtomic(p3CfgPath, p3Raw, 0o600)
		}
	}
	if layout == "asar" {
		asarPath := filepath.Join(res, "ion-dist.asar")
		if err := e.backupClaudeZh(m, asarPath); err != nil {
			return nil, err
		}
		if err := e.backupClaudeZh(m, claudeInfoPlistPath(res)); err != nil {
			return nil, err
		}
		newAsar := filepath.Join(res, "ion-dist.asar.token-helper-new")
		if err := buildAsar(filepath.Join(patchRes, "ion-dist"), newAsar, asarUnpacked, asarExecutable); err != nil {
			_ = os.Remove(newAsar)
			return nil, fmt.Errorf("重打包 ion-dist.asar 失败，汉化未生效：%w", err)
		}
		arc, aerr := readAsar(newAsar)
		if aerr != nil || arc.entry("i18n/zh-CN.json") == nil {
			_ = os.Remove(newAsar)
			return nil, fmt.Errorf("重打包后的 ion-dist.asar 校验未通过，汉化未生效")
		}
		if err := os.Rename(newAsar, asarPath); err != nil {
			return nil, fmt.Errorf("替换 ion-dist.asar 失败：%w", err)
		}
		slots, serr := e.syncAsarIntegrity(res, oldAsarHash, arc.headerHash())
		if serr != nil {
			return nil, serr
		}
		if len(m.Slots) == 0 {
			m.Slots = slots
		}
		if verr := e.verifyAsarIntegrity(res, arc.headerHash()); verr != nil {
			return nil, verr
		}
		if rerr := e.resignClaudeApp(res); rerr != nil {
			return nil, fmt.Errorf("汉化后重签名/校验失败，Claude 可能无法启动，请点一键还原或重装官方版：%w", rerr)
		}
		e.claudeZhLog("asar repacked and integrity synced")
	}
	if err := e.saveClaudeZhManifest(m); err != nil {
		return nil, err
	}
	failed := e.claudeZhVerify(res)
	// 白名单未命中但 en-US 兜底已合并时界面仍中文，不判失败（日志已记录）。
	if claudeZhEnMerged(res) || (layout == "asar" && claudeZhAsarEnMerged(res)) {
		kept := failed[:0]
		for _, f := range failed {
			if !strings.Contains(f, "白名单") {
				kept = append(kept, f)
			}
		}
		failed = kept
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("汉化写入后校验未通过，未生效项：%s。日志见 ~/.token-helper/logs/claude-zh.log，请把日志发回排查", strings.Join(failed, "；"))
	}
	msg := "Claude 桌面端已汉化并自动重新打开，即可看到中文界面（主窗口/侧边栏/设置；系统菜单与在线页面可能仍为英文）。Claude 升级后若变回英文，回来重新点一键汉化"
	_ = whitelistFile
	return &ApplyResult{Tool: "claude-desktop-zh", ConfigPath: res, Message: msg}, nil
}

// RestoreClaudeZh 一键还原汉化（逐字恢复备份、删除新增中文文件）。
func (e *Engine) RestoreClaudeZh() (result *ApplyResult, err error) {
	defer func() {
		if err != nil {
			e.claudeZhLog("restore failed: %v", err)
		} else {
			e.claudeZhLog("restore ok")
		}
	}()
	if e.claudeDesktopRunning() {
		if qerr := e.quitClaudeDesktop(); qerr != nil {
			return nil, qerr
		}
		defer func() {
			if err == nil {
				e.reopenClaudeDesktop()
			}
		}()
	}
	m, merr := e.claudeZhManifest()
	if merr != nil || len(m.Files) == 0 {
		return nil, fmt.Errorf("没有汉化备份可还原（可能尚未汉化）")
	}
	// 还原前另存一个带时间戳的备份版本（备份历史保留，不随还原删除）。
	if err := e.snapshotBeforeChange("claude-desktop-zh", "delocalize"); err != nil {
		return nil, fmt.Errorf("还原前备份当前状态失败，已取消还原: %w", err)
	}
	for _, f := range m.Files {
		if f.Existed {
			data, err := os.ReadFile(filepath.Join(e.claudeZhBackupDir(), f.BackupFile))
			if err != nil {
				return nil, fmt.Errorf("备份文件丢失：%s", f.BackupFile)
			}
			if err := writeFileAtomic(f.Path, data, 0o644); err != nil {
				return nil, err
			}
		} else {
			_ = os.Remove(f.Path)
		}
	}
	if len(m.Slots) > 0 {
		e.restoreFrameworkSlots(m.Slots)
	}
	if res := e.claudeZhResourcesDir(); res != "" {
		if rerr := e.resignClaudeApp(res); rerr != nil {
			return nil, fmt.Errorf("还原后重签名/校验失败，Claude 可能无法启动，请重装官方版：%w", rerr)
		}
	}
	_ = os.RemoveAll(e.claudeZhBackupDir())
	return &ApplyResult{Tool: "claude-desktop-zh", Message: "已还原为汉化前的原始状态，Claude 已自动重新打开"}, nil
}
