package core

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings 是 token-helper 自身的本地设置。
// API Key 只存本机应用目录，文件权限 0600，永不上传。
// 系统钥匙串（Keychain/DPAPI）集成预留 SecretStore 接口，第二期接入。
type Settings struct {
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey"`
	Model    string `json:"model"`
	NodesURL string `json:"nodesUrl,omitempty"` // 远程节点列表地址，空=内置列表
}

// SecretStore 抽象 Key 的存取，当前实现为本地 0600 文件。
type SecretStore interface {
	Load() (*Settings, error)
	Save(*Settings) error
}

func (e *Engine) settingsPath() string {
	return filepath.Join(e.AppDir, "settings.json")
}

// LoadSettings 读取本地设置；不存在返回空设置。
func (e *Engine) LoadSettings() (*Settings, error) {
	data, err := os.ReadFile(e.settingsPath())
	if os.IsNotExist(err) {
		return &Settings{}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return &Settings{}, nil // 设置损坏不阻塞使用，回到空设置
	}
	return &s, nil
}

// SaveSettings 以 0600 权限原子保存本地设置。
func (e *Engine) SaveSettings(s *Settings) error {
	if err := os.MkdirAll(e.AppDir, 0o700); err != nil {
		return err
	}
	data, err := marshalJSON(s)
	if err != nil {
		return err
	}
	return writeFileAtomic(e.settingsPath(), data, 0o600)
}

// Load / Save 实现 SecretStore（Engine 本身即当前实现）。
func (e *Engine) Load() (*Settings, error) { return e.LoadSettings() }
func (e *Engine) Save(s *Settings) error   { return e.SaveSettings(s) }

var _ SecretStore = (*Engine)(nil)
