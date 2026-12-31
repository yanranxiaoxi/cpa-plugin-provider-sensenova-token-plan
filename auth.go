package main

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed connect.html
var page []byte

type credential struct {
	Note          string        `json:"note,omitempty"`
	Type          string        `json:"type"`
	Console       *grant        `json:"quota_auth,omitempty"`
	Login         *consoleLogin `json:"console_login,omitempty"`
	RetryAt       int64         `json:"quota_retry_at,omitempty"`
	OAuthProvider string        `json:"oauth_provider"`
	AuthKind      string        `json:"auth_kind"`
	Key           string        `json:"api_key"`
	Disabled      bool          `json:"disabled,omitempty"`
	Proxy         string        `json:"proxy_url,omitempty"`
	Prefix        string        `json:"prefix,omitempty"`
}

func parse(raw []byte) (credential, error) {
	var k credential
	if json.Unmarshal(raw, &k) != nil || k.Type != provider || strings.TrimSpace(k.Key) == "" || strings.ContainsAny(k.Key, "\r\n") {
		return credential{}, errors.New("无效的 SenseNova 认证文件")
	}
	return k, nil
}
func (k credential) id() string {
	sum := sha256.Sum256([]byte(k.Key))
	return fmt.Sprintf("%s-%x", provider, sum[:10])
}
func (k credential) auth(raw []byte, name string) api.AuthData {
	id := k.id()
	a := api.AuthData{ID: id, Provider: provider, FileName: cmp.Or(name, id+".json"), Label: "SenseNova · " + id[len(id)-6:], StorageJSON: raw, ProxyURL: k.Proxy, Prefix: k.Prefix, Disabled: k.Disabled, Attributes: map[string]string{"auth_provider": provider}, Metadata: object{"note": k.Note, "auth_kind": "oauth"}}
	if k.Console != nil && (k.Console.Refresh != "" || k.Login.active()) && !k.Disabled {
		// CPA selects bulk refresh by metadata, and schedules by interval.
		// Never give the inference key the console's access-token expiry.
		now := time.Now()
		delay := refreshDelay(k.Console, now)
		if k.Console.Refresh == "" {
			delay = max(int64(1), min(int64(86400), k.Console.Expires-now.Unix()))
		} else {
			a.Metadata["refresh_token"] = k.Console.Refresh
		}
		if k.RetryAt > now.Unix() {
			delay = min(int64(86400), k.RetryAt-now.Unix())
		}
		a.Metadata["refresh_interval_seconds"] = delay
		a.NextRefreshAfter = now.Add(time.Duration(delay) * time.Second)
	}
	return a
}

type login struct {
	until time.Time
	auth  *api.AuthData
	busy  bool
}

func (s *service) start(raw []byte) (any, error) {
	var r api.AuthLoginStartRequest
	if json.Unmarshal(raw, &r) != nil || r.Provider != provider {
		return nil, errors.New("invalid login")
	}
	// A relative link opens on the address the user is viewing CPAMC with. CPA does
	// not tell plugins that address, so CPAMC's copy button needs CPA_ORIGIN.
	origin := strings.TrimRight(os.Getenv("CPA_ORIGIN"), "/")
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return nil, errors.New("invalid CPA_ORIGIN")
		}
		origin += "/"
	}
	state := rand.Text()
	d := &login{until: time.Now().Add(5 * time.Minute)}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, v := range s.pending {
		if time.Now().After(v.until) {
			delete(s.pending, key)
		}
	}
	if len(s.pending) >= 64 {
		return nil, errors.New("too many pending logins")
	}
	s.pending[state] = d
	time.AfterFunc(time.Until(d.until), func() { s.mu.Lock(); defer s.mu.Unlock(); delete(s.pending, state) })
	return api.AuthLoginStartResponse{Provider: provider, State: state, URL: origin + "v0/resource/plugins/" + pluginID + "/connect?state=" + url.QueryEscape(state), ExpiresAt: d.until}, nil
}
func (s *service) poll(state string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.pending[state]
	if d == nil || !time.Now().Before(d.until) {
		return api.AuthLoginPollResponse{Status: api.AuthLoginStatusError, Message: "请重新发起接入"}, nil
	}
	if d.auth == nil {
		return api.AuthLoginPollResponse{Status: api.AuthLoginStatusPending}, nil
	}
	delete(s.pending, state)
	return api.AuthLoginPollResponse{Status: api.AuthLoginStatusSuccess, Auth: *d.auth}, nil
}
func result(status int, msg string) api.ManagementResponse {
	b, _ := json.Marshal(object{"message": msg})
	return api.ManagementResponse{StatusCode: status, Headers: http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}}, Body: b}
}
func (s *service) manage(c client, r api.ManagementRequest) (any, error) {
	if r.Method == "GET" && strings.HasSuffix(r.Path, "/connect") {
		return api.ManagementResponse{StatusCode: 200, Body: page, Headers: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-store"}, "Referrer-Policy": {"no-referrer"}, "Content-Security-Policy": {"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"}}}, nil
	}
	if r.Method != "POST" || len(r.Body) > 65536 {
		return result(400, "请求无效"), nil
	}
	var in struct {
		State        string
		Key          string
		Username     string
		Password     string
		SavePassword bool `json:"save_password"`
	}
	if !strings.HasSuffix(r.Path, "/sensenova/connect") || json.Unmarshal(r.Body, &in) != nil || len(in.Key) > 1024 || !strings.HasPrefix(in.Key, "sk-") || strings.ContainsAny(in.Key, "\r\n ") {
		return result(400, "请检查 API Key"), nil
	}
	s.mu.Lock()
	d := s.pending[in.State]
	if d == nil || d.busy || d.auth != nil || !time.Now().Before(d.until) {
		s.mu.Unlock()
		return result(409, "接入已处理或超时"), nil
	}
	in.Username = strings.TrimSpace(in.Username)
	if (in.Username == "") != (in.Password == "") || (in.SavePassword && in.Username == "") || len(in.Username) > 256 || strings.ContainsAny(in.Username, "\r\n") || len(in.Password) > 1024 {
		s.mu.Unlock()
		return result(400, "控制台账号和密码须一起填写"), nil
	}
	if in.Username != "" {
		if time.Since(s.lastAttempt) < time.Minute {
			s.mu.Unlock()
			return result(429, "请至少间隔一分钟再登录控制台"), nil
		}
		s.lastAttempt = time.Now()
	}
	d.busy = true
	s.mu.Unlock()
	k := credential{Type: provider, AuthKind: "oauth", OAuthProvider: provider, Key: in.Key}
	_, err := c.models(k)
	if err == nil && in.Username != "" {
		login := optedIn(in.SavePassword, in.Username, in.Password)
		g, loginErr := s.console.login(in.Username, in.Password)
		in.Password = ""
		if loginErr == nil {
			_, loginErr = s.console.readQuota(g)
		}
		if loginErr != nil {
			s.mu.Lock()
			delete(s.pending, in.State)
			s.mu.Unlock()
			return result(422, loginErr.Error()), nil
		}
		k.Console = g
		k.Login = login
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d.busy = false
	if err != nil {
		return result(422, "无法读取 Token Plan 模型，请核对密钥和网络"), nil
	}
	if s.pending[in.State] != d || !time.Now().Before(d.until) {
		return result(409, "接入超时"), nil
	}
	raw, _ := json.Marshal(k)
	a := k.auth(raw, "")
	d.auth = &a
	return result(200, a.ID), nil
}
