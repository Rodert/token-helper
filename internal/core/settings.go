// App settings persistence; never contains plain-text keys.
package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Settings 是 token-helper 自身的本地设置。
// 非敏感字段存 ~/.token-helper/settings.json；API Key、账号会话、
// Bridge 实例令牌等敏感字段优先存系统钥匙串，不可用时回退 0600 文件
// （见 secrets.go），永不上传。旧版 settings.json 中的明文 apiKey
// 会在读取时自动迁移到密钥存储并从设置文件清除。
type Settings struct {
	BaseURL    string            `json:"baseUrl"`
	APIKey     string            `json:"apiKey,omitempty"`     // 仅内存传递，落盘时抽走
	Model      string            `json:"model"`                // 全局默认模型（兼容旧版/桥）
	ToolModels map[string]string `json:"toolModels,omitempty"` // 每工具模型选择（用户可改）
	NodesURL   string            `json:"nodesUrl,omitempty"`   // 远程节点列表地址覆盖；"off"=关闭

	PlatformURL       string            `json:"platformUrl,omitempty"` // 账号/短码对接的平台地址
	AuthPath          string            `json:"authPath,omitempty"`    // 浏览器授权页路径（默认 /token-helper/authorize）
	Username          string            `json:"username,omitempty"`
	KeepBridgeOnClose bool              `json:"keepBridgeOnClose"`       // 关窗口不退出，本地桥后台运行
	BridgeEnabled     *bool             `json:"bridgeEnabled,omitempty"` // 本地桥开关：nil=默认开启，用户手动关后为 false
	BridgePort        int               `json:"bridgePort,omitempty"`
	SecretBackend     string            `json:"secretBackend,omitempty"`
	SecretWarning     string            `json:"secretWarning,omitempty"`
	Session           string            `json:"-"`                        // 账号会话凭据（内存传递，存钥匙串）
	BridgeToken       string            `json:"-"`                        // 本地桥实例令牌（内存传递，存钥匙串）
	ToolKeys          map[string]string `json:"-"`                        // 各工具专属 API Key（内存传递，逐个存钥匙串）
	ToolKeysMasked    map[string]string `json:"toolKeysMasked,omitempty"` // 专属 Key 脱敏展示（界面标识用）
	ToolGroups        map[string]string `json:"toolGroups,omitempty"`     // 每工具所选平台分组（授权登录后选分组自动建 Key）
	ToolTokenIDs      map[string]int64  `json:"toolTokenIds,omitempty"`   // 每工具专属令牌 ID（复用，不重复创建）
}

const (
	secretAPIKey      = "api-key"
	secretSession     = "account-session"
	secretBridgeToken = "bridge-token"
)

func secretToolKey(tool ToolID) string { return "tool-key-" + string(tool) }

// MaskAPIKey 脱敏展示：只露首尾各 4 位。
func MaskAPIKey(k string) string {
	k = strings.TrimSpace(k)
	if len(k) <= 8 {
		if k == "" {
			return ""
		}
		return "••••"
	}
	return k[:4] + "••••" + k[len(k)-4:]
}

// ResolveToolKey 专属 Key 优先，没填专属则回退顶部通用 Key。
func (s *Settings) ResolveToolKey(tool ToolID, fallback string) string {
	if s != nil {
		if k := strings.TrimSpace(s.ToolKeys[string(tool)]); k != "" {
			return k
		}
	}
	return strings.TrimSpace(fallback)
}

// ResolveToolModel 每工具模型：用户选择优先，否则工具默认模型。
func (s *Settings) ResolveToolModel(tool ToolID) string {
	if s != nil {
		if m := strings.TrimSpace(s.ToolModels[string(tool)]); m != "" {
			return m
		}
	}
	return DefaultModelFor(tool)
}

// SecretStore 抽象设置的存取（Engine 实现）。
type SecretStore interface {
	Load() (*Settings, error)
	Save(*Settings) error
}

func (e *Engine) settingsPath() string {
	return filepath.Join(e.AppDir, "settings.json")
}

// LoadSettings 读取本地设置并合并密钥存储中的敏感字段。
func (e *Engine) LoadSettings() (*Settings, error) {
	s := &Settings{}
	data, err := os.ReadFile(e.settingsPath())
	switch {
	case err == nil:
		_ = json.Unmarshal(data, s) // 损坏不阻塞，回到空设置
	case os.IsNotExist(err):
	default:
		return nil, err
	}
	if migrated := MigratePlatformURL(s.PlatformURL); migrated != s.PlatformURL {
		s.PlatformURL = migrated
		_ = e.saveSettingsFile(s)
	}
	box := e.secrets()
	if legacyKey := strings.TrimSpace(s.APIKey); legacyKey != "" {
		box.set(secretAPIKey, legacyKey)
		s.APIKey = ""
		_ = e.saveSettingsFile(s)
	}
	s.APIKey = box.get(secretAPIKey)
	s.Session = box.get(secretSession)
	s.BridgeToken = box.get(secretBridgeToken)
	s.ToolKeys = map[string]string{}
	s.ToolKeysMasked = map[string]string{}
	for _, d := range toolDefs {
		if k := box.get(secretToolKey(d.id)); k != "" {
			s.ToolKeys[string(d.id)] = k
			s.ToolKeysMasked[string(d.id)] = MaskAPIKey(k)
		}
	}
	s.SecretBackend, s.SecretWarning = e.SecretStatus()
	return s, nil
}

// SaveSettings 保存设置：敏感字段进密钥存储，其余进 settings.json（0600）。
func (e *Engine) SaveSettings(s *Settings) error {
	box := e.secrets()
	box.set(secretAPIKey, strings.TrimSpace(s.APIKey))
	if s.Session != "" {
		box.set(secretSession, s.Session)
	}
	if s.BridgeToken != "" {
		box.set(secretBridgeToken, s.BridgeToken)
	}
	for tool, k := range s.ToolKeys {
		box.set(secretToolKey(ToolID(tool)), strings.TrimSpace(k))
	}
	return e.saveSettingsFile(s)
}

func (e *Engine) saveSettingsFile(s *Settings) error {
	if err := os.MkdirAll(e.AppDir, 0o700); err != nil {
		return err
	}
	clone := *s
	clone.APIKey = "" // 明文 Key 永不进 settings.json
	clone.ToolKeysMasked = nil
	clone.SecretBackend = ""
	clone.SecretWarning = ""
	data, err := marshalJSON(&clone)
	if err != nil {
		return err
	}
	return writeFileAtomic(e.settingsPath(), data, 0o600)
}

// ClearSession 清除账号会话（退出登录）。
func (e *Engine) ClearSession() { e.secrets().set(secretSession, "") }

// Load / Save 实现 SecretStore（Engine 本身即实现）。
func (e *Engine) Load() (*Settings, error) { return e.LoadSettings() }
func (e *Engine) Save(s *Settings) error   { return e.SaveSettings(s) }

var _ SecretStore = (*Engine)(nil)

// SaveToolKey 保存/清除某工具的专属 API Key（空字符串=清除，回退通用 Key）。
func (e *Engine) SaveToolKey(tool ToolID, key string) error {
	valid := false
	for _, d := range toolDefs {
		if d.id == tool {
			valid = true
		}
	}
	if !valid {
		return errUnknownTool(tool)
	}
	e.secrets().set(secretToolKey(tool), strings.TrimSpace(key))
	// 手动保存/清除专属 Key 后，分组自动建 Key 的记录不再代表当前 Key，
	// 一并清除，避免界面误示分组来源（EnsureToolGroupKey 保存后会重新记录）。
	if s, err := e.LoadSettings(); err == nil &&
		(s.ToolGroups[string(tool)] != "" || s.ToolTokenIDs[string(tool)] != 0) {
		delete(s.ToolGroups, string(tool))
		delete(s.ToolTokenIDs, string(tool))
		_ = e.SaveSettings(s)
	}
	return nil
}

// SaveToolModel 保存某工具的模型选择（空=清除，回退工具默认模型）。
func (e *Engine) SaveToolModel(tool ToolID, model string) error {
	valid := false
	for _, d := range toolDefs {
		if d.id == tool {
			valid = true
		}
	}
	if !valid {
		return errUnknownTool(tool)
	}
	s, _ := e.LoadSettings()
	if s.ToolModels == nil {
		s.ToolModels = map[string]string{}
	}
	if strings.TrimSpace(model) == "" {
		delete(s.ToolModels, string(tool))
	} else {
		s.ToolModels[string(tool)] = strings.TrimSpace(model)
	}
	return e.SaveSettings(s)
}

// MigratePlatformURL 浏览器授权平台地址迁移：空值或旧版默认的 chongplus
// 节点地址一律改为默认平台 ai.silicogrove.com；用户手动改过的其他地址不动。
func MigratePlatformURL(u string) string {
	n := NormalizeBase(u)
	if n == "" || n == "https://ai.chongplus.plus" || n == "https://api.chongplus.plus" {
		return DefaultPlatformURL
	}
	return n
}
