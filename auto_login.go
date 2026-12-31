package main

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Only an explicit, successful interactive login creates this private storage
// field. Never copy it to metadata or honor legacy top-level password fields.
type consoleLogin struct {
	Enabled  bool   `json:"enabled"`
	Account  string `json:"account"`
	Password string `json:"password"`
}

func optedIn(save bool, account, password string) *consoleLogin {
	if !save {
		return nil
	}
	return &consoleLogin{Enabled: true, Account: strings.TrimSpace(account), Password: password}
}
func (l *consoleLogin) active() bool {
	return l != nil && l.Enabled && strings.TrimSpace(l.Account) != "" && len(l.Account) <= 256 && !strings.ContainsAny(l.Account, "\r\n") && l.Password != "" && len(l.Password) <= 1024
}

var errAutoStopped = errors.New("商汤自动重新授权未成功，已停止自动登录，请从 OAuth 接入页手动重新关联控制台；模型密钥不受影响")
var errLoginCooldown = errors.New("商汤控制台登录过于频繁，稍后再试")

// Caller holds quotaMu. A password fallback runs once for a rejected grant,
// never for an ordinary transport error. A new grant must match the previous
// subject and pass the normal quota read before it can replace the old one.
func (s *service) reauthorize(k credential) (*grant, error) {
	oldID := accountSubject(k.Console.Access)
	if oldID == "" || k.Disabled || k.OAuthProvider != "" && k.OAuthProvider != provider {
		return nil, errAutoStopped
	}
	s.mu.Lock()
	if time.Since(s.lastAttempt) < time.Minute {
		s.mu.Unlock()
		return nil, errLoginCooldown
	}
	s.lastAttempt = time.Now()
	s.mu.Unlock()
	g, err := s.console.login(k.Login.Account, k.Login.Password)
	if err != nil || g == nil || g.Refresh == "" || g.Expires <= time.Now().Unix() || oldID != accountSubject(g.Access) {
		return nil, errAutoStopped
	}
	if _, err = s.console.readQuota(g); err != nil {
		return nil, errAutoStopped
	}
	return g, nil
}

func stoppedLogin(raw []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return raw
	}
	delete(fields, "console_login")
	delete(fields, "password")
	fields["quota_refresh_error"], _ = json.Marshal(errAutoStopped.Error())
	fields["quota_retry_at"], _ = json.Marshal(time.Now().Add(24 * time.Hour).Unix())
	fields["refresh_interval_seconds"], _ = json.Marshal(86400)
	data, _ := json.Marshal(fields)
	return data
}
