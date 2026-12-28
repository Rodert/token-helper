package core

// macOS ad-hoc re-signing after patching Claude.app. Mechanism ported from
// javaht/claude-desktop-zh-cn (MIT): sign nested Mach-O files and bundles
// inside-out, preserving entitlements (sanitized for ad-hoc), hardened
// runtime options, and an identifier-only designated requirement.
// A plain `codesign --deep --sign -` strips entitlements (allow-jit,
// virtualization, ...) and library validation then kills Electron at
// launch (EXC_BREAKPOINT, Claude 20.3155.1 real-device crash 2026-12-28).
import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

var adhocRestrictedEntitlementKeys = map[string]bool{
	"application-identifier": true, "aps-environment": true,
	"beta-reports-active": true, "com.apple.application-identifier": true,
	"inter-app-audio": true, "keychain-access-groups": true,
}

func sanitizeEntitlementsForAdhoc(ent map[string]any, extraRestricted map[string]bool) map[string]any {
	if len(ent) == 0 {
		return ent
	}
	out := map[string]any{}
	for k, v := range ent {
		if adhocRestrictedEntitlementKeys[k] || extraRestricted[k] ||
			strings.HasPrefix(k, "com.apple.developer.") ||
			strings.HasPrefix(k, "com.apple.private.") {
			continue
		}
		out[k] = v
	}
	// Ad-hoc has no Team ID: without this, hardened-runtime library
	// validation fails loading bundled frameworks at launch.
	out["com.apple.security.cs.disable-library-validation"] = true
	return out
}

// --- minimal XML plist dict parse/serialize (entitlements shapes) ---

type plistNode struct {
	XMLName  xml.Name
	Content  string      `xml:",innerxml"`
	Children []plistNode `xml:",any"`
}

func parsePlistValue(n plistNode) any {
	switch n.XMLName.Local {
	case "true":
		return true
	case "false":
		return false
	case "string", "key":
		return html.UnescapeString(strings.TrimSpace(n.Content))
	case "array":
		out := []any{}
		for _, c := range n.Children {
			out = append(out, parsePlistValue(c))
		}
		return out
	case "dict":
		out := map[string]any{}
		for i := 0; i+1 < len(n.Children); i += 2 {
			k, _ := parsePlistValue(n.Children[i]).(string)
			out[k] = parsePlistValue(n.Children[i+1])
		}
		return out
	}
	return html.UnescapeString(strings.TrimSpace(n.Content))
}

func parseXMLPlistDict(data []byte) map[string]any {
	start := bytes.Index(data, []byte("<plist"))
	end := bytes.LastIndex(data, []byte("</plist>"))
	if start < 0 || end < 0 {
		return nil
	}
	var root plistNode
	if err := xml.Unmarshal(data[start:end+len("</plist>")], &root); err != nil {
		return nil
	}
	for _, c := range root.Children {
		if c.XMLName.Local == "dict" {
			if m, ok := parsePlistValue(c).(map[string]any); ok {
				return m
			}
		}
	}
	return nil
}

func writePlistValue(sb *strings.Builder, v any) {
	switch t := v.(type) {
	case bool:
		if t {
			sb.WriteString("<true/>")
		} else {
			sb.WriteString("<false/>")
		}
	case string:
		sb.WriteString("<string>" + html.EscapeString(t) + "</string>")
	case []any:
		sb.WriteString("<array>")
		for _, item := range t {
			writePlistValue(sb, item)
		}
		sb.WriteString("</array>")
	case map[string]any:
		sb.WriteString("<dict>")
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			sb.WriteString("<key>" + html.EscapeString(k) + "</key>")
			writePlistValue(sb, t[k])
		}
		sb.WriteString("</dict>")
	default:
		sb.WriteString("<string>" + html.EscapeString(fmt.Sprint(t)) + "</string>")
	}
}

func serializeXMLPlistDict(m map[string]any) []byte {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	sb.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n<plist version=\"1.0\">\n")
	writePlistValue(&sb, m)
	sb.WriteString("\n</plist>\n")
	return []byte(sb.String())
}

func loadEntitlements(path string) map[string]any {
	out, err := exec.Command("codesign", "-d", "--entitlements", ":-", path).Output()
	if err != nil || len(bytes.Trim(out, "\x00 \n")) == 0 {
		return map[string]any{}
	}
	if m := parseXMLPlistDict(out); m != nil {
		return m
	}
	return map[string]any{}
}

func provisioningEntitlementKeys(app string) map[string]bool {
	keys := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(app, "Contents", "embedded.provisionprofile"))
	if err != nil {
		return keys
	}
	if m := parseXMLPlistDict(data); m != nil {
		if ent, ok := m["Entitlements"].(map[string]any); ok {
			for k := range ent {
				keys[k] = true
			}
		}
	}
	return keys
}

func appBundleIdentifier(app string) string {
	data, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	if m := parseXMLPlistDict(data); m != nil {
		if v, ok := m["CFBundleIdentifier"].(string); ok {
			return v
		}
	}
	// binary plist: identifier string sits next to its key
	if idx := bytes.Index(data, []byte("CFBundleIdentifier")); idx >= 0 {
		re := regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9_-]*(\.[a-zA-Z][a-zA-Z0-9_-]*)+`)
		for _, cand := range re.FindAll(data[idx:], -1) {
			if s := string(cand); s != "CFBundleIdentifier" && strings.Contains(s, ".") {
				return s
			}
		}
	}
	return ""
}

func signPath(path, entDir string, restricted map[string]bool, designatedReq string) error {
	ent := sanitizeEntitlementsForAdhoc(loadEntitlements(path), restricted)
	args := []string{"--force", "--sign", "-", "--timestamp=none",
		"--options", "runtime", "--preserve-metadata=identifier,flags"}
	if len(ent) > 0 {
		ep := filepath.Join(entDir, fmt.Sprintf("%x.plist", len(path)*31+len(ent)))
		// unique per path
		h := 0
		for _, c := range path {
			h = h*31 + int(c)
		}
		ep = filepath.Join(entDir, fmt.Sprintf("%d.plist", h))
		if err := os.WriteFile(ep, serializeXMLPlistDict(ent), 0o600); err != nil {
			return err
		}
		args = append(args, "--entitlements", ep)
	}
	if designatedReq != "" {
		args = append(args, "-r", "=designated => "+designatedReq)
	}
	args = append(args, path)
	out, err := exec.Command("codesign", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("重签名失败 %s：%s", path, strings.TrimSpace(string(out)))
	}
	return nil
}

// resignClaudeApp re-signs the patched app inside-out and verifies the
// result (codesign --verify --deep --strict). Error means the app may not
// launch: caller must surface it, never report success.
func (e *Engine) resignClaudeApp(res string) error {
	if runtime.GOOS != "darwin" || e.ClaudeZhResourcesDir != "" {
		return nil
	}
	app := filepath.Dir(filepath.Dir(res))
	entDir, err := os.MkdirTemp("", "token-helper-entitlements.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(entDir)
	restricted := provisioningEntitlementKeys(app)
	var fileTargets, bundleTargets []string
	_ = filepath.Walk(filepath.Join(app, "Contents"), func(path string, info os.FileInfo, err error) error {
		if err != nil || path == filepath.Join(app, "Contents") {
			return nil
		}
		if info.IsDir() {
			if strings.HasSuffix(path, ".app") || strings.HasSuffix(path, ".framework") {
				bundleTargets = append(bundleTargets, path)
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".dylib" || ext == ".node" || ext == ".so" || info.Mode()&0o111 != 0 {
			fileTargets = append(fileTargets, path)
		}
		return nil
	})
	depth := func(p string) int { return strings.Count(p, string(os.PathSeparator)) }
	sort.Slice(fileTargets, func(i, j int) bool { return depth(fileTargets[i]) > depth(fileTargets[j]) })
	sort.Slice(bundleTargets, func(i, j int) bool { return depth(bundleTargets[i]) > depth(bundleTargets[j]) })
	e.claudeZhLog("codesign resign inside-out: %d files, %d bundles", len(fileTargets), len(bundleTargets)+1)
	for _, p := range fileTargets {
		if err := signPath(p, entDir, restricted, ""); err != nil {
			return err
		}
	}
	for _, p := range bundleTargets {
		if err := signPath(p, entDir, restricted, ""); err != nil {
			return err
		}
	}
	dr := ""
	if id := appBundleIdentifier(app); id != "" {
		dr = fmt.Sprintf("identifier %q", id)
	}
	if err := signPath(app, entDir, restricted, dr); err != nil {
		return err
	}
	out, err := exec.Command("codesign", "--verify", "--deep", "--strict", app).CombinedOutput()
	e.claudeZhLog("codesign verify err=%v out=%s", err, strings.TrimSpace(string(out)))
	if err != nil {
		return fmt.Errorf("重签名后校验未通过，Claude 可能无法启动：%s", strings.TrimSpace(string(out)))
	}
	return nil
}
