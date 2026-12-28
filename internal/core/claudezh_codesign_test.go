package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeEntitlementsForAdhoc(t *testing.T) {
	ent := map[string]any{
		"com.apple.application-identifier":       "TEAM.com.anthropic.claudefordesktop",
		"com.apple.developer.associated-domains": []any{"webcredentials:claude.ai"},
		"com.apple.developer.team-identifier":    "TEAM",
		"com.apple.private.security.storage.X":   true,
		"aps-environment":                        "production",
		"keychain-access-groups":                 []any{"TEAM.group"},
		"com.apple.security.cs.allow-jit":        true,
		"com.apple.security.virtualization":      true,
		"com.apple.security.device.camera":       true,
	}
	cleaned := sanitizeEntitlementsForAdhoc(ent, map[string]bool{})
	for _, k := range []string{"com.apple.application-identifier", "com.apple.developer.associated-domains",
		"com.apple.developer.team-identifier", "com.apple.private.security.storage.X",
		"aps-environment", "keychain-access-groups"} {
		if _, ok := cleaned[k]; ok {
			t.Fatalf("restricted key kept: %s", k)
		}
	}
	for _, k := range []string{"com.apple.security.cs.allow-jit", "com.apple.security.virtualization",
		"com.apple.security.device.camera", "com.apple.security.cs.disable-library-validation"} {
		if cleaned[k] != true {
			t.Fatalf("required key missing/false: %s", k)
		}
	}
	if len(sanitizeEntitlementsForAdhoc(map[string]any{}, nil)) != 0 {
		t.Fatal("empty entitlements must stay empty")
	}
	// plist roundtrip
	rt := parseXMLPlistDict(serializeXMLPlistDict(cleaned))
	if rt["com.apple.security.cs.disable-library-validation"] != true {
		t.Fatalf("plist roundtrip: %v", rt)
	}
}

func TestVerifyAsarIntegrityMismatch(t *testing.T) {
	home := t.TempDir()
	res := filepath.Join(home, "Claude.app", "Contents", "Resources")
	_ = os.MkdirAll(res, 0o755)
	hash := strings.Repeat("a", 64)
	plist := filepath.Join(home, "Claude.app", "Contents", "Info.plist")
	_ = os.WriteFile(plist, []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>ElectronAsarIntegrity</key><dict><key>Resources/ion-dist.asar</key><dict><key>algorithm</key><string>SHA256</string><key>hash</key><string>`+hash+`</string></dict></dict></dict></plist>`), 0o644)
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper")}
	if err := e.verifyAsarIntegrity(res, hash); err != nil {
		t.Fatal(err)
	}
	if err := e.verifyAsarIntegrity(res, strings.Repeat("b", 64)); err == nil {
		t.Fatal("mismatched hash must fail verification")
	}
}
