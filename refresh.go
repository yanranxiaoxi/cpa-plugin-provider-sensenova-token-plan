package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// The host commits auth.refresh after the RPC returns. A mutex alone cannot
// protect that gap: another caller can still hold a pre-rotation snapshot.
type rotation struct {
	next  *grant
	err   error
	until time.Time
}

// Caller holds quotaMu. Keep a bounded replay window for stale snapshots.
func (s *service) rotate(k credential, rejected bool) (*grant, error) {
	if s.rotations == nil {
		s.rotations = make(map[[32]byte]rotation)
	}
	now := time.Now()
	for key, v := range s.rotations {
		if !v.until.After(now) {
			delete(s.rotations, key)
		}
	}
	key := sha256.Sum256([]byte(k.Key + "\x00" + k.Console.Refresh + "\x00" + k.Console.Access))
	if k.Console.Refresh == "" && !rejected && k.Console.Expires > now.Unix() {
		return k.Console, nil
	}
	if v, ok := s.rotations[key]; ok {
		return v.next, v.err
	}
	next, err := s.console.renew(k.Console)
	if k.Login.active() && (errors.Is(err, errReauth) || k.Console.Refresh == "" && (rejected || k.Console.Expires <= now.Unix())) {
		next, err = s.reauthorize(k)
	}
	ttl := 2 * time.Minute
	if err != nil {
		ttl = 15 * time.Second
		if errors.Is(err, errAutoStopped) {
			// Keep the failure latched even if CPA could not persist the opt-out.
			ttl = 24 * time.Hour
		}
	} else {
		// A delayed request for generation N must not roll N+2 back to N+1.
		for id, v := range s.rotations {
			if v.next != nil && *v.next == *k.Console {
				v.next = next
				s.rotations[id] = v
			}
		}
		if next.Access == k.Console.Access && next.Refresh == k.Console.Refresh {
			ttl = time.Duration(refreshDelay(next, time.Now())) * time.Second
		}
	}
	if len(s.rotations) >= 512 {
		for id := range s.rotations {
			delete(s.rotations, id)
			break
		}
	}
	s.rotations[key] = rotation{next, err, time.Now().Add(ttl)}
	return next, err
}

func updatedGrant(raw []byte, g *grant) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("商汤认证文件格式异常")
	}
	fields["quota_auth"], _ = json.Marshal(g)
	// CPA merges metadata into storage. Keep its mirror current on quota saves too.
	fields["refresh_token"], _ = json.Marshal(g.Refresh)
	fields["refresh_interval_seconds"], _ = json.Marshal(refreshDelay(g, time.Now()))
	delete(fields, "quota_refresh_error")
	delete(fields, "quota_retry_at")
	return json.Marshal(fields)
}

func refreshDelay(g *grant, now time.Time) int64 {
	remaining := min(int64(86400), g.Expires-now.Unix())
	if remaining <= 0 {
		return 1
	}
	return max(int64(1), remaining-min(int64(120), remaining/2))
}

func (s *service) refreshConsole(r api.AuthRefreshRequest, k credential) (api.AuthRefreshResponse, error) {
	if k.Disabled {
		return api.AuthRefreshResponse{}, errors.New("凭据已禁用")
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	raw := r.StorageJSON
	// A queued refresh must not undo a later opt-out or use stale credentials.
	var next *grant
	var err error
	if k.Login.active() && s.host != nil {
		var list struct {
			Files []api.HostAuthFileEntry `json:"files"`
		}
		c := client{host: s.host}
		if r.AuthID != "" {
			_ = c.call(abi.MethodHostAuthList, object{}, &list)
		}
		var index string
		for _, f := range list.Files {
			if f.ID == r.AuthID && !f.Disabled && (f.Provider == provider || f.Type == provider) {
				index = f.AuthIndex
				break
			}
		}
		current, f, e := readLink(c, index, "")
		if e != nil || current.Key != k.Key || current.Console == nil {
			// Do not authorize on a snapshot that cannot be reconciled. A failed
			// refresh RPC would also penalize the still-valid inference key.
			err = errChanged
		} else {
			if *current.Console != *k.Console || !current.Login.active() || *current.Login != *k.Login {
				// Another caller or a manual re-link already changed this grant.
				next = current.Console
			}
			k, raw = current, f.JSON
		}
	}
	if err == nil && next == nil {
		next, err = s.rotate(k, false)
	}
	if err == nil && next != k.Console {
		raw, err = updatedGrant(raw, next)
		if err == nil {
			k.Console = next
			k.RetryAt = 0
		}
	}
	if errors.Is(err, errAutoStopped) {
		raw = stoppedLogin(raw)
		k.Login = nil
	}
	// Leave filename resolution to CPA (users can rename their files).
	a := k.auth(raw, "")
	a.FileName = ""
	if r.AuthID != "" {
		a.ID = r.AuthID
	}
	if err != nil {
		// A failed refresh RPC marks the entire credential unavailable on CPA.
		// Keep inference active and report the auxiliary failure through quota.
		retry := 5 * time.Minute
		if errors.Is(err, errReauth) || errors.Is(err, errAutoStopped) || (k.Console.Refresh == "" && !k.Login.active()) {
			retry = 24 * time.Hour
		}
		a.Metadata["quota_refresh_error"] = err.Error()
		a.Metadata["refresh_interval_seconds"] = int64(retry / time.Second)
		a.NextRefreshAfter = time.Now().Add(retry)
		a.Metadata["quota_retry_at"] = a.NextRefreshAfter.Unix()
	}
	return api.AuthRefreshResponse{Auth: a, NextRefreshAfter: a.NextRefreshAfter}, nil
}
