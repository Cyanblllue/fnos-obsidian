package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const hashIterations = 100000

type VaultEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	AddedAt string `json:"addedAt"`
}

type AppConfig struct {
	PasswordSalt  string       `json:"passwordSalt"`
	PasswordHash  string       `json:"passwordHash"`
	SessionSecret string       `json:"sessionSecret"`
	Vaults        []VaultEntry `json:"vaults"`
	ActiveVaultID string       `json:"activeVaultId"`
	Theme         string       `json:"theme"`
}

type Store struct {
	mu       sync.RWMutex
	filePath string
	cfg      AppConfig
}

func LoadStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	fp := filepath.Join(dataDir, "app_config.json")
	s := &Store{
		filePath: fp,
		cfg: AppConfig{
			Vaults: []VaultEntry{},
			Theme:  "dark",
		},
	}

	raw, err := os.ReadFile(fp)
	if err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.cfg); err != nil {
			return nil, fmt.Errorf("parse app_config.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) && err != nil {
		return nil, fmt.Errorf("read app_config.json: %w", err)
	}

	changed := false
	if s.cfg.SessionSecret == "" {
		sec, err := randomHex(32)
		if err != nil {
			return nil, err
		}
		s.cfg.SessionSecret = sec
		changed = true
	}
	if s.cfg.Vaults == nil {
		s.cfg.Vaults = []VaultEntry{}
	}
	if s.cfg.Theme == "" {
		s.cfg.Theme = "dark"
	}
	if changed {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func derivePasswordHash(saltHex, password string) string {
	h := sha256.Sum256([]byte(saltHex + ":" + password))
	for i := 1; i < hashIterations; i++ {
		var buf [64]byte
		copy(buf[:32], h[:])
		sum := sha256.Sum256([]byte(password))
		copy(buf[32:], sum[:])
		h = sha256.Sum256(buf[:])
	}
	return hex.EncodeToString(h[:])
}

func (s *Store) HasPassword() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.PasswordHash != "" && s.cfg.PasswordSalt != ""
}

func (s *Store) SetPassword(newPassword string) error {
	if len(newPassword) < 4 {
		return errors.New("密码长度至少需要 4 位")
	}
	salt, err := randomHex(16)
	if err != nil {
		return err
	}
	sec, err := randomHex(32)
	if err != nil {
		return err
	}
	hash := derivePasswordHash(salt, newPassword)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.PasswordSalt = salt
	s.cfg.PasswordHash = hash
	s.cfg.SessionSecret = sec
	return s.saveLocked()
}

func (s *Store) VerifyPassword(password string) bool {
	s.mu.RLock()
	salt := s.cfg.PasswordSalt
	expected := s.cfg.PasswordHash
	s.mu.RUnlock()

	if salt == "" || expected == "" {
		return false
	}
	actual := derivePasswordHash(salt, password)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

func (s *Store) SessionSecret() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.SessionSecret
}

func (s *Store) Snapshot() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.Vaults = make([]VaultEntry, len(s.cfg.Vaults))
	copy(cp.Vaults, s.cfg.Vaults)
	return cp
}

func (s *Store) AddOrSelectVault(cleanPath, customName string) (VaultEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, v := range s.cfg.Vaults {
		if v.Path == cleanPath {
			if customName != "" && customName != v.Name {
				for i := range s.cfg.Vaults {
					if s.cfg.Vaults[i].ID == v.ID {
						s.cfg.Vaults[i].Name = customName
						v = s.cfg.Vaults[i]
					}
				}
			}
			s.cfg.ActiveVaultID = v.ID
			return v, s.saveLocked()
		}
	}

	id, err := randomHex(8)
	if err != nil {
		return VaultEntry{}, err
	}
	name := customName
	if name == "" {
		name = filepath.Base(cleanPath)
	}
	entry := VaultEntry{
		ID:      id,
		Name:    name,
		Path:    cleanPath,
		AddedAt: time.Now().Format(time.RFC3339),
	}
	s.cfg.Vaults = append(s.cfg.Vaults, entry)
	s.cfg.ActiveVaultID = entry.ID
	return entry, s.saveLocked()
}

func (s *Store) SelectVault(id string) (VaultEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, v := range s.cfg.Vaults {
		if v.ID == id {
			s.cfg.ActiveVaultID = id
			return v, s.saveLocked()
		}
	}
	return VaultEntry{}, errors.New("未找到指定的 Vault")
}

func (s *Store) RenameVault(id, newName string) (VaultEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.cfg.Vaults {
		if s.cfg.Vaults[i].ID == id {
			s.cfg.Vaults[i].Name = newName
			return s.cfg.Vaults[i], s.saveLocked()
		}
	}
	return VaultEntry{}, errors.New("未找到指定的 Vault")
}

func (s *Store) RemoveVault(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := make([]VaultEntry, 0, len(s.cfg.Vaults))
	found := false
	for _, v := range s.cfg.Vaults {
		if v.ID == id {
			found = true
			continue
		}
		next = append(next, v)
	}
	if !found {
		return errors.New("未找到指定的 Vault")
	}
	s.cfg.Vaults = next
	if s.cfg.ActiveVaultID == id {
		if len(next) > 0 {
			s.cfg.ActiveVaultID = next[0].ID
		} else {
			s.cfg.ActiveVaultID = ""
		}
	}
	return s.saveLocked()
}

func (s *Store) ActiveVault() (VaultEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, v := range s.cfg.Vaults {
		if v.ID == s.cfg.ActiveVaultID {
			return v, true
		}
	}
	if len(s.cfg.Vaults) > 0 {
		return s.cfg.Vaults[0], true
	}
	return VaultEntry{}, false
}
