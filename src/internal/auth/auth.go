package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"fnos-obsidian/internal/config"
)

const CookieName = "fnos_obsidian_sid"

type Manager struct {
	store *config.Store

	mu          sync.Mutex
	failedCount map[string]int
	lockUntil   map[string]time.Time
}

func NewManager(store *config.Store) *Manager {
	return &Manager{
		store:       store,
		failedCount: make(map[string]int),
		lockUntil:   make(map[string]time.Time),
	}
}

func (m *Manager) CheckRateLimit(clientKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if until, ok := m.lockUntil[clientKey]; ok {
		if time.Now().Before(until) {
			sec := int(time.Until(until).Seconds()) + 1
			return fmt.Errorf("密码尝试过多，请等待 %d 秒后再试", sec)
		}
		delete(m.lockUntil, clientKey)
		delete(m.failedCount, clientKey)
	}
	return nil
}

func (m *Manager) RecordLoginResult(clientKey string, success bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if success {
		delete(m.failedCount, clientKey)
		delete(m.lockUntil, clientKey)
		return
	}
	m.failedCount[clientKey]++
	if m.failedCount[clientKey] >= 6 {
		m.lockUntil[clientKey] = time.Now().Add(30 * time.Second)
	}
}

func (m *Manager) IssueToken(remember bool) (string, time.Duration, error) {
	ttl := 24 * time.Hour
	if remember {
		ttl = 30 * 24 * time.Hour
	}
	now := time.Now().Unix()
	exp := time.Now().Add(ttl).Unix()
	nonceBytes := make([]byte, 12)
	if _, err := rand.Read(nonceBytes); err != nil {
		return "", 0, err
	}
	payload := fmt.Sprintf("%d.%d.%s", now, exp, hex.EncodeToString(nonceBytes))
	sig := m.sign(payload)
	return payload + "." + sig, ttl, nil
}

func (m *Manager) sign(payload string) string {
	secret := m.store.SessionSecret()
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func (m *Manager) VerifyRequest(r *http.Request) bool {
	if !m.store.HasPassword() {
		return false
	}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 4 {
		return false
	}
	payload := strings.Join(parts[:3], ".")
	sig := parts[3]
	expected := m.sign(payload)
	if subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) != 1 {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false
	}
	return time.Now().Unix() < exp
}

func SetSessionCookie(w http.ResponseWriter, token string, ttl time.Duration, remember bool) {
	cookie := &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if remember {
		cookie.MaxAge = int(ttl.Seconds())
		cookie.Expires = time.Now().Add(ttl)
	}
	http.SetCookie(w, cookie)
}

func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
