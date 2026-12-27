// Secret storage: system keychain first, 0600 local file fallback with UI warning.
package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/zalando/go-keyring"
)

// 密钥存储：优先系统钥匙串（macOS Keychain / Windows 凭据管理器 /
// Linux Secret Service），不可用时回退到应用目录下 0600 权限文件，
// 并通过 Settings.SecretBackend/SecretWarning 告知界面。

const keyringService = "token-helper"

// KVStore 是底层键值密钥存储，可注入以便测试。
type KVStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// ErrSecretNotFound 表示密钥不存在（区别于存储不可用）。
var ErrSecretNotFound = errors.New("secret not found")

type keyringStore struct{}

func (keyringStore) Get(key string) (string, error) {
	v, err := keyring.Get(keyringService, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrSecretNotFound
	}
	return v, err
}
func (keyringStore) Set(key, value string) error {
	if value == "" {
		return keyring.Delete(keyringService, key)
	}
	return keyring.Set(keyringService, key, value)
}
func (keyringStore) Delete(key string) error {
	err := keyring.Delete(keyringService, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// fileStore 是钥匙串不可用时的回退：~/.token-helper/secrets.json（0600）。
type fileStore struct{ path string }

func (f *fileStore) load() (map[string]string, error) {
	data, err := os.ReadFile(f.path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(data, &m); err != nil {
		return map[string]string{}, nil // 损坏不阻塞，视为无密钥
	}
	return m, nil
}

func (f *fileStore) save(m map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	data, err := marshalJSON(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(f.path, data, 0o600)
}

func (f *fileStore) Get(key string) (string, error) {
	m, err := f.load()
	if err != nil {
		return "", err
	}
	v, ok := m[key]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}

func (f *fileStore) Set(key, value string) error {
	m, err := f.load()
	if err != nil {
		return err
	}
	if value == "" {
		delete(m, key)
	} else {
		m[key] = value
	}
	return f.save(m)
}

func (f *fileStore) Delete(key string) error {
	if _, err := os.Stat(f.path); os.IsNotExist(err) {
		return nil // 无回退文件时不创建
	}
	return f.Set(key, "")
}

// secretBox 管理密钥读写与回退状态。primary 可为 nil（直接用文件）。
type secretBox struct {
	mu      sync.Mutex
	primary KVStore
	file    KVStore
	backend string // "keyring" | "file"
	warning string
}

func (e *Engine) secrets() *secretBox {
	if e.secretBox != nil {
		return e.secretBox
	}
	e.secretBox = &secretBox{
		primary: e.Keyring, // nil 时下方默认 keyringStore
		file:    &fileStore{path: filepath.Join(e.AppDir, "secrets.json")},
		backend: "keyring",
	}
	if e.secretBox.primary == nil && !e.DisableKeyring {
		e.secretBox.primary = keyringStore{}
	}
	if e.DisableKeyring {
		e.secretBox.backend = "file"
		e.secretBox.warning = "系统钥匙串已禁用，密钥保存在本机 0600 文件中"
	}
	return e.secretBox
}

func (b *secretBox) get(key string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.primary != nil && b.backend == "keyring" {
		v, err := b.primary.Get(key)
		if err == nil {
			return v
		}
		if errors.Is(err, ErrSecretNotFound) {
			// 钥匙串可用但无此密钥：再查回退文件（迁移场景）。
			if fv, ferr := b.file.Get(key); ferr == nil {
				return fv
			}
			return ""
		}
		b.fallbackLocked(err)
	}
	v, _ := b.file.Get(key)
	return v
}

func (b *secretBox) set(key, value string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.primary != nil && b.backend == "keyring" {
		if err := b.primary.Set(key, value); err == nil {
			_ = b.file.Delete(key) // 清掉回退文件中的旧副本
			return
		} else {
			b.fallbackLocked(err)
		}
	}
	_ = b.file.Set(key, value)
}

func (b *secretBox) fallbackLocked(err error) {
	b.backend = "file"
	b.warning = "系统钥匙串不可用（" + err.Error() + "），密钥已回退保存到本机 0600 文件"
}

// SecretStatus 返回当前密钥存储后端与警告（供界面提示）。
func (e *Engine) SecretStatus() (backend, warning string) {
	b := e.secrets()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.backend, b.warning
}
