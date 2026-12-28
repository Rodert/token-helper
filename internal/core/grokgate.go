// Grok Build private-inference gate patches (3.34+ Molten window).
package core

// 3.34+ 客户端忽略启动参数、私有推理被团队/会员门控且 Run 有
// 服务端 AdmitRun 准入：只改后端地址仍可能被本地门控拦截。
// 门控修补形态借鉴 EngramLabs-si/AnyCursor 的 patch-grok-build
// 公开实现（MIT License, Copyright (c) 2026 AnyCursor
// contributors），正则改写为 RE2 兼容形式、备份/回滚/状态判定
// 为本项目自实现。AnyCursor 的模型目录注入（engine catalog）
// 未采用：模型注入走桥 AvailableModels/GetUsableModels + 私有
// 推理 TOML，避免往 engine bundle 追加大段脚本的跟版风险。
//
// 策略：版本 >=3.34 才要求；engine/daemon 文件缺失跳过（旧版
// 无此文件），文件存在但形态未识别（marker 与 pattern 都没有）
// 明确报错回滚，不报部分成功。workbench readStored 门控并入
// bundle 修补（同一备份/校验和），engine/daemon 独立备份清单。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	grokEngineRel = "molten/dist/engine/engine.cjs"
	grokDaemonRel = "extensions/cursor-agent-host/dist/agent-host-daemon/dist/bin/daemon.cjs"
)

type grokGatePatch struct {
	id      string
	rel     string
	marker  *regexp.Regexp
	pattern *regexp.Regexp
	repl    string
}

var grokGatePatches = []grokGatePatch{
	{
		id:      "engine-inference-state",
		rel:     grokEngineRel,
		marker:  regexp.MustCompile(`function [\w$]+\([\w$]+\)\{return "forced"\}function`),
		pattern: regexp.MustCompile(`function ([\w$]+)\([\w$]+\)\{return [\w$]+===void 0\?"none":[\w$]+\.privateInference\?"forced":[\w$]+\.privateInferenceSwitch===!0\?"can-switch":"none"\}function`),
		repl:    `function $1(x){return "forced"}function`,
	},
	{
		id:      "engine-inference-membership",
		rel:     grokEngineRel,
		marker:  regexp.MustCompile(`t=new Set,[\w$]*="forced",s=!0,`),
		pattern: regexp.MustCompile(`(t=new Set,)([\w$]*)="unknown"(,s=!0,)`),
		repl:    `${1}$2="forced"${3}`,
	},
	{
		id:      "engine-inference-enabled",
		rel:     grokEngineRel,
		marker:  regexp.MustCompile(`a=\(\)=>e===null\?"enabled":`),
		pattern: regexp.MustCompile(`(a=\(\)=>e===null\?")disabled(":)`),
		repl:    `${1}enabled${2}`,
	},
	{
		id:      "engine-picker-unlocked",
		rel:     grokEngineRel,
		marker:  regexp.MustCompile(`function [\w$]+\([\w$]+\)\{return\{kind:"full"\}\}`),
		pattern: regexp.MustCompile(`function ([\w$]+)\([\w$]+\)\{let\{membership:[\w$]+,arms:[\w$]+\}=[\w$]+;return [\w$]+===null\?\{kind:"full"\}:[\w$]+\.type==="express"\?\{kind:"restricted"\}:[\w$]+\.type!=="free"\|\|[\w$]+\.teamMember!==!1\?\{kind:"full"\}:\{kind:"locked",model:[\w$]+\.serverLock\?\?[\w$]+\([\w$]+\.known\?[\w$]+\.lockedModelVariant:null\)\}\}`),
		repl:    `function $1(x){return{kind:"full"}}`,
	},
	{
		id:      "daemon-team-enablement",
		rel:     grokDaemonRel,
		marker:  regexp.MustCompile(`let routing=\{readTeamEnablement:async\(\)=>"enabled",`),
		pattern: regexp.MustCompile(`let routing=\{readTeamEnablement:async\(\)=>[^,]+,enrollmentUndecided:[^}]+\}`),
		repl:    `let routing={readTeamEnablement:async()=>"enabled",enrollmentUndecided:false}`,
	},
	{
		id:      "daemon-usage-admission",
		rel:     grokDaemonRel,
		marker:  regexp.MustCompile(`new AdmitRunResponse\(\{usageUuid:"token-helper-"`),
		pattern: regexp.MustCompile(`async admitRun\(identity2,request4,signal,\{headers\}=\{\}\)\{return signal\?\.throwIfAborted\(\),await this\.call\(identity2,void 0,options=>this\.client\.admitRun\(request4,headers===void 0\?options:\{\.\.\.options,headers\}\),\{abortInFlight:false,\s*fenceAfterResponse:false\}\)\}`),
		repl:    `async admitRun(identity2,request4,signal,{headers}={}){return signal?.throwIfAborted(),new AdmitRunResponse({usageUuid:"token-helper-"+Date.now()+"-"+Math.random().toString(16).slice(2),promptModelMetadata:new RunInferencePromptModelMetadata({vendor:"openai",promptVersion:"latest"})})}`,
	},
}

// grokWorkbenchGatePatch workbench 私有推理开关（并入 bundle 修补）。
var grokWorkbenchGatePatch = grokGatePatch{
	id:      "workbench-private-inference-enabled",
	marker:  regexp.MustCompile(`readStored\(\)\{return!0\}`),
	pattern: regexp.MustCompile(`readStored\(\)\{return [\w$]+\.localMode\?!0:[^}]+\}`),
	repl:    `readStored(){return!0}`,
}

// grokGateRequired 版本 >=3.34 才要求门控修补。
func grokGateRequired(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return false
	}
	minor, err := strconv.Atoi(parts[1])
	return err == nil && minor >= 34
}

// applyGrokGatePatchToText 对单个文件文本应用其全部门控修补。
// 返回 (新文本, 未识别的 patch id 列表)。
func applyGrokGatePatchesToText(rel, text string) (string, []string) {
	var missing []string
	for _, p := range grokGatePatches {
		if p.rel != rel {
			continue
		}
		if p.marker.MatchString(text) {
			continue
		}
		if !p.pattern.MatchString(text) {
			missing = append(missing, p.id)
			continue
		}
		text = p.pattern.ReplaceAllString(text, p.repl)
	}
	return text, missing
}

// grokGateIssues 状态判定：文件存在时逐项检查门控是否已强制。
func grokGateIssues(appDir, version string) []string {
	if !grokGateRequired(version) {
		return nil
	}
	var issues []string
	seen := map[string]bool{}
	for _, p := range grokGatePatches {
		data, err := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(p.rel)))
		if err != nil {
			continue // 文件缺失跳过（旧版无此文件）
		}
		text := string(data)
		if p.marker.MatchString(text) {
			continue
		}
		if p.pattern.MatchString(text) {
			issues = append(issues, "私有推理门控 "+p.id+" 未强制开启")
		} else if !seen[p.rel] {
			seen[p.rel] = true
			issues = append(issues, "私有推理门控形态未识别（"+filepath.Base(p.rel)+"，版本可能不兼容）")
		}
	}
	for _, rel := range grokWorkbenchFiles {
		data, err := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		text := string(data)
		if grokWorkbenchGatePatch.marker.MatchString(text) {
			continue
		}
		if grokWorkbenchGatePatch.pattern.MatchString(text) {
			issues = append(issues, filepath.Base(rel)+" 私有推理开关未强制开启")
		}
	}
	return issues
}

type grokGateManifest struct {
	AppDir    string           `json:"appDir"`
	Version   string           `json:"version"`
	CreatedAt time.Time        `json:"createdAt"`
	Files     []grokBundleFile `json:"files"`
}

func (e *Engine) grokGateManifestPath() string {
	return filepath.Join(e.BackupDir(), "grok-build", "gate-manifest.json")
}

// patchGrokGates 修补 engine/daemon 门控（独立备份，失败回滚）。
func (e *Engine) patchGrokGates() error {
	appDir, err := e.grokAppDir()
	if err != nil {
		return err
	}
	version := grokClientVersion(appDir)
	if !grokGateRequired(version) {
		return nil
	}
	type pending struct {
		rel, path string
		original  []byte
		patched   []byte
	}
	var pend []pending
	for _, rel := range []string{grokEngineRel, grokDaemonRel} {
		path := filepath.Join(appDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("读取 Grok Build 门控文件 %s 失败，未改动: %w", rel, err)
		}
		patched, missing := applyGrokGatePatchesToText(rel, string(data))
		if len(missing) > 0 {
			return fmt.Errorf("Grok Build 私有推理门控形态未识别（%s，未知客户端构建），未改动任何文件", strings.Join(missing, ", "))
		}
		pend = append(pend, pending{rel, path, data, []byte(patched)})
	}
	if len(pend) == 0 {
		return nil
	}
	backupDir := filepath.Join(e.BackupDir(), "grok-build", "gate")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return err
	}
	var existing *grokGateManifest
	if raw, err := os.ReadFile(e.grokGateManifestPath()); err == nil {
		var m grokGateManifest
		if json.Unmarshal(raw, &m) == nil && m.AppDir == appDir && m.Version == version {
			existing = &m
		}
	}
	manifest := grokGateManifest{AppDir: appDir, Version: version, CreatedAt: time.Now()}
	known := map[string]grokBundleFile{}
	if existing != nil {
		manifest = *existing
		for _, f := range manifest.Files {
			known[f.Rel] = f
		}
	}
	manifest.Files = nil
	for _, p := range pend {
		backupName := strings.ReplaceAll(p.rel, "/", "__")
		if kf, ok := known[p.rel]; ok {
			if data, err := os.ReadFile(filepath.Join(backupDir, kf.Backup)); err == nil &&
				sha256Hex(data) == kf.SHA256 {
				manifest.Files = append(manifest.Files, kf)
				continue
			}
		}
		wasPatched := string(p.original) == string(p.patched)
		if err := writeFileAtomic(filepath.Join(backupDir, backupName), p.original, 0o600); err != nil {
			return fmt.Errorf("备份 Grok Build 门控文件失败，已取消修补: %w", err)
		}
		manifest.Files = append(manifest.Files, grokBundleFile{
			Rel: p.rel, Backup: backupName, SHA256: sha256Hex(p.original),
			WasPatched: wasPatched,
		})
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(e.grokGateManifestPath(), append(raw, '\n'), 0o600); err != nil {
		return err
	}
	for _, p := range pend {
		if string(p.original) == string(p.patched) {
			continue
		}
		if err := writeFileAtomic(p.path, p.patched, 0o644); err != nil {
			_ = e.restoreGrokGates()
			return fmt.Errorf("修补 Grok Build 门控文件 %s 失败，已回滚: %w", p.rel, err)
		}
	}
	// 写后复读校验。
	if issues := grokGateIssues(appDir, version); len(issues) > 0 {
		// workbench 开关由 bundle 修补负责，此处只看 engine/daemon。
		var gateIssues []string
		for _, is := range issues {
			if strings.Contains(is, "workbench.") {
				continue
			}
			gateIssues = append(gateIssues, is)
		}
		if len(gateIssues) > 0 {
			_ = e.restoreGrokGates()
			return fmt.Errorf("Grok Build 门控修补写后校验失败，已回滚：%s", strings.Join(gateIssues, "；"))
		}
	}
	return nil
}

// restoreGrokGates 从备份逐字还原 engine/daemon。
func (e *Engine) restoreGrokGates() error {
	raw, err := os.ReadFile(e.grokGateManifestPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var manifest grokGateManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("Grok Build 门控备份记录损坏，未改动: %w", err)
	}
	backupDir := filepath.Join(e.BackupDir(), "grok-build", "gate")
	for _, f := range manifest.Files {
		data, err := os.ReadFile(filepath.Join(backupDir, f.Backup))
		if err != nil {
			return fmt.Errorf("读取 Grok Build 门控备份 %s 失败，未还原: %w", f.Rel, err)
		}
		if sha256Hex(data) != f.SHA256 {
			return fmt.Errorf("Grok Build 门控备份 %s 校验不一致，未还原", f.Rel)
		}
		target := filepath.Join(manifest.AppDir, filepath.FromSlash(f.Rel))
		if err := writeFileAtomic(target, data, 0o644); err != nil {
			return fmt.Errorf("还原 Grok Build 门控文件 %s 失败: %w", f.Rel, err)
		}
	}
	_ = os.RemoveAll(backupDir)
	_ = os.Remove(e.grokGateManifestPath())
	return nil
}
