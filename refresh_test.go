package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const linked = `{"type":"sensenova-token-plan","api_key":"fixture","note":"keep","priority":9,"quota_auth":{"access_token":"old","refresh_token":"before","expires_at":1}}`

func TestHostAndQuotaShareRotation(t *testing.T) {
	s := newService(nil)
	k, _ := parse([]byte(linked))
	var count atomic.Int32
	s.console.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == poolURL {
			return response(200, `{"plan":{"name":"Demo"},"pools":[{"pool_type":"default","window_5h":{"limit":10,"remaining":5}}]}`), nil
		}
		count.Add(1)
		return response(200, `{"access_token":"fresh","refresh_token":"after","expires_in":3600}`), nil
	})
	c := client{host: func(m string, b []byte) ([]byte, error) {
		switch m {
		case abi.MethodHostAuthGet:
			return reply(api.HostAuthGetResponse{Name: "renamed.json", JSON: json.RawMessage(linked)})
		case abi.MethodHostAuthSave:
			if !strings.Contains(string(b), "after") {
				t.Error("missing updated token")
			}
			return reply(object{})
		}
		t.Error(m)
		return nil, nil
	}}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, e := s.quota(c, k, "idx"); e != nil {
			t.Error(e)
		}
	}()
	go func() {
		defer wg.Done()
		req, _ := json.Marshal(api.AuthRefreshRequest{AuthID: "keep-id", StorageJSON: []byte(linked)})
		out, e := s.dispatch(abi.MethodAuthRefresh, req)
		if e != nil {
			t.Error(e)
			return
		}
		a := out.(api.AuthRefreshResponse).Auth
		if a.ID != "keep-id" || a.Metadata["refresh_token"] != "after" || a.Metadata["note"] != "keep" || !strings.Contains(string(a.StorageJSON), `"priority":9`) || a.Metadata["expired"] != nil || time.Until(a.NextRefreshAfter) < 57*time.Minute {
			t.Error("incorrect metadata or schedule")
		}
	}()
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("duplicate renewal")
	}
}
func TestHostAuxiliaryError(t *testing.T) {
	for _, body := range []string{`{"error":"invalid_grant"}`, `{"error":"server_error"}`} {
		s := newService(nil)
		s.console.transport = roundTrip(func(*http.Request) (*http.Response, error) { return response(400, body), nil })
		k, _ := parse([]byte(linked))
		r, e := s.refreshConsole(api.AuthRefreshRequest{StorageJSON: []byte(linked)}, k)
		if e != nil || r.Auth.Disabled || r.Auth.Metadata["quota_refresh_error"] == nil || string(r.Auth.StorageJSON) != linked || time.Until(r.NextRefreshAfter) < 4*time.Minute {
			t.Fatal("failed isolation")
		}
	}
	k, _ := parse([]byte(fixture))
	a := k.auth([]byte(fixture), "")
	if a.Metadata["refresh_token"] != nil || a.Metadata["refresh_interval_seconds"] != nil {
		t.Fatal("key-only account scheduled")
	}
}
