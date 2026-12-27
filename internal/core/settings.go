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
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey,omitempty"` // 仅内存传递，落盘时抽走
	Model    string `json:"model"`
	NodesURL string `json:"nodesUrl,omitempty"` // 远程节点列表地址覆盖；"off"=关闭

	PlatformURL       string `json:"platformUrl,omitempty"` // 账号/短码对接的平台地址
	Username          string `json:"username,omitempty"`
	KeepBridgeOnClose bool   `json:"keepBridgeOnClose"` // 关窗口不退出，Bridge 后台运行
	BridgePort        int    `json:"bridgePort,omitempty"`
	SecretBackend     string `json:"secretBackend,omitempty"`
	SecretWarning     string `json:"secretWarning,omitempty"`
	Session           string `json:"-"` // 账号会话凭据（内存传递，存钥匙串）
	BridgeToken       string `json:"-"` // Bridge 实例令牌（内存传递，存钥匙串）
}

const (
	secretAPIKey      = "api-key"
	secretSession     = "account-session"
	secretBridgeToken = "bridge-token"
)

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
	box := e.secrets()
	if legacyKey := strings.TrimSpace(s.APIKey); legacyKey != "" {
		box.set(secretAPIKey, legacyKey)
		s.APIKey = ""
		_ = e.saveSettingsFile(s)
	}
	s.APIKey = box.get(secretAPIKey)
	s.Session = box.get(secretSession)
	s.BridgeToken = box.get(secretBridgeToken)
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
	return e.saveSettingsFile(s)
}

func (e *Engine) saveSettingsFile(s *Settings) error {
	if err := os.MkdirAll(e.AppDir, 0o700); err != nil {
		return err
	}
	clone := *s
	clone.APIKey = "" // 明文 Key 永不进 settings.json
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
