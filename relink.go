package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed relink.html
var relinkPage []byte
var revisionKey = []byte(rand.Text())
var errChanged = errors.New("认证文件已变更、停用或不可用，请重新加载列表")

type relinkInput struct {
	Action, Index, Revision, Account, Password, Code, State string
	SavePassword                                            bool `json:"save_password"`
}

// An opaque, process-local revision binds the selection to the original file.
func linkRevision(f api.HostAuthGetResponse) string {
	mac := hmac.New(sha256.New, revisionKey)
	var fields map[string]json.RawMessage
	if json.Unmarshal(f.JSON, &fields) != nil {
		return ""
	}
	_ = json.NewEncoder(mac).Encode([]any{f.AuthIndex, f.Name, fields})
	return hex.EncodeToString(mac.Sum(nil))
}
func readLink(c client, index, revision string) (credential, api.HostAuthGetResponse, error) {
	var f api.HostAuthGetResponse
	if index == "" || len(index) > 256 || c.call(abi.MethodHostAuthGet, object{"auth_index": index}, &f) != nil || f.AuthIndex != index || !strings.HasSuffix(f.Name, ".json") || strings.ContainsAny(f.Name, "/\\\x00") || len(f.JSON) > 2<<20 {
		return credential{}, f, errChanged
	}
	k, e := parse(f.JSON)
	if e != nil || k.Disabled || k.OAuthProvider != "" && k.OAuthProvider != provider || revision != "" && linkRevision(f) != revision {
		return credential{}, f, errChanged
	}
	return k, f, nil
}
func (s *service) saveLink(c client, index, revision string, apply func(credential, map[string]json.RawMessage) error) error {
	if revision == "" {
		return errChanged
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	k, f, err := readLink(c, index, revision)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(f.JSON, &doc) != nil {
		return errChanged
	}
	if err = apply(k, doc); err != nil {
		return err
	}
	raw, e := json.Marshal(doc)
	if e != nil {
		return errChanged
	}
	next, e := parse(raw)
	if e != nil || next.id() != k.id() || next.Disabled {
		return errChanged
	}
	var saved api.HostAuthSaveResponse
	if c.call(abi.MethodHostAuthSave, object{"name": f.Name, "json": json.RawMessage(raw)}, &saved) != nil {
		return errors.New("未能确认保存，请刷新授权状态")
	}
	_, after, e := readLink(c, index, "")
	if e != nil || after.Name != f.Name || !linkSaved(after.JSON, doc) {
		return errors.New("未能确认写入结果，请刷新授权状态")
	}
	return nil
}
func (s *service) relink(c client, r api.ManagementRequest) api.ManagementResponse {
	if r.Method == http.MethodGet {
		return api.ManagementResponse{StatusCode: 200, Body: relinkPage, Headers: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-store"}, "Referrer-Policy": {"no-referrer"}, "Content-Security-Policy": {"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'"}}}
	}
	var in relinkInput
	if r.Method != "POST" || !strings.HasSuffix(r.Path, "/sensenova/relink") || len(r.Body) > 8192 || json.Unmarshal(r.Body, &in) != nil {
		return resultJSON(400, object{"message": "请求无效"})
	}
	if in.Action == "list" {
		var list struct {
			Files []api.HostAuthFileEntry `json:"files"`
		}
		if c.call(abi.MethodHostAuthList, object{}, &list) != nil {
			return resultJSON(502, object{"message": "无法读取凭据列表"})
		}
		files := []object{}
		for _, f := range list.Files {
			if f.Disabled || f.AuthIndex == "" || (f.Provider != provider && f.Type != provider) {
				continue
			}
			k, file, e := readLink(c, f.AuthIndex, "")
			if e != nil {
				continue
			}
			status, expiry := linkStatus(k, file.JSON)
			files = append(files, object{"index": f.AuthIndex, "revision": linkRevision(file), "name": file.Name, "note": k.Note, "status": status, "expires": expiry, "saved_password": k.Login.active()})
		}
		return resultJSON(200, object{"files": files})
	}
	if in.Action == "login" && (in.Index == "" || len(in.Revision) != 64 || strings.TrimSpace(in.Account) == "" || len(in.Account) > 256 || strings.ContainsAny(in.Account, "\r\n") || in.Password == "" || len(in.Password) > 1024) {
		return resultJSON(400, object{"message": "请选择凭据并填写控制台账号和密码"})
	}
	return s.relinkLogin(c, in)
}
func resultJSON(status int, body object) api.ManagementResponse {
	r := result(status, "")
	r.Body, _ = json.Marshal(body)
	return r
}
func linkStatus(k credential, raw []byte) (string, int64) {
	if k.Console == nil {
		return "未关联", 0
	}
	exp := k.Console.Expires
	var state struct {
		Error string `json:"quota_refresh_error"`
	}
	_ = json.Unmarshal(raw, &state)
	if state.Error == errAutoStopped.Error() {
		return "自动重新授权已停止，请手动重新关联", exp
	}
	if state.Error != "" && strings.Contains(state.Error, "已失效") || (k.Console.Refresh == "" && !k.Login.active()) {
		return "授权失效，请重新关联", exp
	}
	if state.Error != "" {
		return "上次续期失败，请先刷新额度", exp
	}
	if exp <= time.Now().Unix() {
		return "访问令牌到期，可先刷新额度", exp
	}
	return "访问令牌未到期", exp
}
func linkSaved(raw []byte, doc map[string]json.RawMessage) bool {
	k, e := parse(raw)
	var g grant
	var key string
	var expected *consoleLogin
	if data, ok := doc["console_login"]; ok && json.Unmarshal(data, &expected) != nil {
		return false
	}
	same := k.Login == nil && expected == nil || k.Login != nil && expected != nil && *k.Login == *expected
	return e == nil && same && k.Console != nil && json.Unmarshal(doc["api_key"], &key) == nil && key == k.Key && json.Unmarshal(doc["quota_auth"], &g) == nil && *k.Console == g
}
func (s *service) relinkLogin(c client, in relinkInput) api.ManagementResponse {
	if in.Action != "login" {
		return result(400, "请求无效")
	}
	k, _, e := readLink(c, in.Index, in.Revision)
	if e != nil {
		return result(409, e.Error())
	}
	s.mu.Lock()
	if time.Since(s.lastAttempt) < time.Minute {
		s.mu.Unlock()
		return result(429, "请至少间隔一分钟再登录控制台")
	}
	s.lastAttempt = time.Now()
	s.mu.Unlock()
	login := optedIn(in.SavePassword, strings.TrimSpace(in.Account), in.Password)
	g, e := s.console.login(strings.TrimSpace(in.Account), in.Password)
	in.Password = ""
	if e != nil {
		return result(422, e.Error())
	}
	if _, e = s.console.readQuota(g); e != nil {
		return result(422, "新授权不能查询积分，未更改原凭据")
	}
	if e = s.replaceGrant(c, in.Index, in.Revision, k, g, login); e != nil {
		return result(409, e.Error())
	}
	return result(200, "控制台已重新关联，请返回 CPAMC 刷新额度。")
}
func (s *service) replaceGrant(c client, index, revision string, k credential, g *grant, login *consoleLogin) error {
	if g == nil || g.Access == "" || g.Refresh == "" || g.Expires <= time.Now().Unix() {
		return errors.New("新授权无效")
	}
	if k.Console != nil {
		oldID, newID := accountSubject(k.Console.Access), accountSubject(g.Access)
		if oldID != "" && newID != "" && oldID != newID {
			return errors.New("新旧控制台账号不同，请核对账号")
		}
	}
	return s.saveLink(c, index, revision, func(prev credential, doc map[string]json.RawMessage) error {
		if prev.Key != k.Key {
			return errChanged
		}
		doc["quota_auth"], _ = json.Marshal(g)
		doc["refresh_token"], _ = json.Marshal(g.Refresh)
		doc["refresh_interval_seconds"], _ = json.Marshal(refreshDelay(g, time.Now()))
		delete(doc, "quota_refresh_error")
		delete(doc, "quota_retry_at")
		delete(doc, "password")
		delete(doc, "console_login")
		if login.active() {
			doc["console_login"], _ = json.Marshal(login)
		}
		return nil
	})
}
