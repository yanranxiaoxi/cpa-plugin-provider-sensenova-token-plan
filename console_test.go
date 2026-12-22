package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestCallbackValidation(t *testing.T) {
	h := console{transport: roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected network"); return nil, nil })}.client()
	for _, target := range []string{"https://example.org/?code=x&state=ours", consoleOrigin + "/?code=x&state=other", consoleOrigin + "/?code=x&state=ours&state=bad", consoleOrigin + "/other?code=x&state=ours", "http://platform.sensenova.cn/?code=x&state=ours"} {
		if _, err := walk(context.Background(), h, target, "code", "ours"); err == nil {
			t.Error("unsafe callback")
		}
	}
}

func TestConcurrentRenewalPreservesRules(t *testing.T) {
	s := newService(nil)
	raw := json.RawMessage(`{"type":"sensenova-token-plan","api_key":"fixture","quota_auth":{"access_token":"old","refresh_token":"fixture-rotate","expires_at":1},"excluded_models":["hidden"],"model_aliases":[{"name":"m","alias":"alias"}],"priority":9}`)
	k, _ := parse(raw)
	var renewals atomic.Int32
	s.console.transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case issuer + "/oauth2/token":
			renewals.Add(1)
			if req.Method != "POST" || req.FormValue("refresh_token") != "fixture-rotate" {
				t.Error("bad renewal")
			}
			return response(200, `{"access_token":"updated","refresh_token":"updated-rotate","expires_in":10800}`), nil
		case poolURL:
			if req.Header.Get("Authorization") != "Bearer updated" {
				t.Error("wrong authorization")
			}
			return response(200, `{"plan":{"name":"Test Plan"},"pools":[{"pool_type":"default","window_5h":{"limit":20,"remaining":12}}]}`), nil
		}
		return nil, errors.New("unexpected URL")
	})
	c := client{host: func(method string, b []byte) ([]byte, error) {
		switch method {
		case abi.MethodHostAuthGet:
			return reply(api.HostAuthGetResponse{Name: "account.json", JSON: raw})
		case abi.MethodHostAuthSave:
			var req api.HostAuthSaveRequest
			if json.Unmarshal(b, &req) != nil || req.Name != "account.json" {
				t.Error("bad save")
			}
			raw = req.JSON
			return reply(object{})
		}
		return nil, errors.New("unexpected host RPC")
	}}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := s.quota(c, k, "fixture-index")
			if err != nil || out.Subscription.Plan != "Test Plan" {
				t.Error("quota after refresh failed")
			}
		}()
	}
	wg.Wait()
	if renewals.Load() != 1 {
		t.Fatal("concurrent refresh reused the old grant")
	}
	for _, v := range []string{"updated-rotate", "excluded_models", "model_aliases", `"priority":9`} {
		if !strings.Contains(string(raw), v) {
			t.Fatal("rules or grant lost")
		}
	}
}

func TestRevokedGrantDoesNotDisableModels(t *testing.T) {
	s := newService(nil)
	k, _ := parse([]byte(fixture))
	k.Console = &grant{Access: "old", Refresh: "revoked", Expires: time.Now().Unix() + 900}
	raw, _ := json.Marshal(k)
	s.console.transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == poolURL {
			return response(401, ""), nil
		}
		return response(400, `{"error":"invalid_grant","error_description":"private-data"}`), nil
	})
	c := client{host: func(method string, b []byte) ([]byte, error) {
		if method == abi.MethodHostAuthGet {
			return reply(api.HostAuthGetResponse{Name: "account.json", JSON: raw})
		}
		if method == abi.MethodHostHTTPDo {
			return reply(api.HTTPResponse{StatusCode: 200, Body: []byte(`{"data":[{"id":"m","businesses":["tokenplan"],"output_modalities":["text"]}]}`)})
		}
		t.Fatal("must not overwrite credentials")
		return nil, nil
	}}
	if _, err := s.quota(c, k, "index"); !errors.Is(err, errReauth) {
		t.Fatal("expected reauth")
	}
	if out, err := c.models(k); err != nil || len(out.Models) != 1 {
		t.Fatal("quota error affected model discovery")
	}
}
