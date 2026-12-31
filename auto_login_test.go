package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func testAccess(user string) string {
	return "test." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"`+user+`"}`)) + ".mock"
}

// Exercise the complete client against a transport with no network access.
func mockReauth(t *testing.T, s *service, sub string, status int, calls *atomic.Int32) {
	t.Helper()
	pub, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks, _ := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &pub.PublicKey, KeyID: "public:hydra.openid.id-token"}}})
	var state string
	s.console.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/oauth2/token":
			if r.FormValue("grant_type") == "refresh_token" {
				return response(400, `{"error":"invalid_grant"}`), nil
			}
			out, _ := json.Marshal(object{"access_token": testAccess(sub), "refresh_token": "new-grant", "expires_in": 3600})
			return response(200, string(out)), nil
		case "/oauth2/auth":
			state = r.URL.Query().Get("state")
			rr := response(302, "")
			rr.Request = r
			rr.Header.Set("Location", iam+"/?login_challenge=mock")
			return rr, nil
		case "/.well-known/jwks.json":
			return response(200, string(jwks)), nil
		case "/iam/authn/v1/auth/nova/login":
			calls.Add(1)
			var body object
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["username"] != "fixture-user" || body["is_encrypt"] != true || body["password"] == "fixture-secret" {
				t.Error("unexpected sign-in data")
			}
			b, _ := json.Marshal(object{"redirect": consoleOrigin + "/?state=" + state + "&code=mock"})
			return response(status, string(b)), nil
		case "/lite/console/v1/tokenplan/pool-usage":
			return response(200, `{"plan":{"name":"Demo"},"pools":[{"pool_type":"default","window_5h":{"limit":10,"remaining":5}}]}`), nil
		default:
			t.Error("unknown upstream path")
			return nil, errors.New("unexpected path")
		}
	})
}
func optedCredential() credential {
	k, _ := parse([]byte(linked))
	k.Console.Access = testAccess("same")
	k.Login = optedIn(true, "fixture-user", "fixture-secret")
	return k
}
func TestInteractiveConsentAndRedaction(t *testing.T) {
	for _, save := range []bool{false, true} {
		s := mock(t, func(api.HTTPRequest) string {
			return `{"data":[{"id":"m","businesses":["tokenplan"],"output_modalities":["text"]}]}`
		})
		defer s.Close()
		var calls atomic.Int32
		mockReauth(t, s, "same", 200, &calls)
		l := rpc[api.AuthLoginStartResponse](t, s, abi.MethodAuthLoginStart, api.AuthLoginStartRequest{Provider: provider})
		b, _ := json.Marshal(object{"key": "sk-test", "state": l.State, "save_password": save, "username": "fixture-user", "password": "fixture-secret"})
		res := rpc[api.ManagementResponse](t, s, abi.MethodManagementHandle, api.ManagementRequest{Method: "POST", Path: "/sensenova/connect", Body: b})
		if res.StatusCode != 200 || strings.Contains(string(res.Body), "fixture-") {
			t.Fatal("bad connect result", res.StatusCode)
		}
		a := rpc[api.AuthLoginPollResponse](t, s, abi.MethodAuthLoginPoll, api.AuthLoginPollRequest{State: l.State}).Auth
		k, err := parse(a.StorageJSON)
		meta, _ := json.Marshal(a.Metadata)
		if err != nil || k.Login.active() != save || strings.Contains(string(a.StorageJSON), "fixture-secret") != save || strings.Contains(string(meta), "fixture-") {
			t.Fatal("consent or redaction")
		}
		if calls.Load() != 1 {
			t.Fatal("login count")
		}
	}
}
func TestAutoRecoveryTriggers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		httpCode int
		body     string
		opt      bool
	}{
		{"expired legacy", 400, `{"error":"invalid_grant"}`, false},
		{"permission", 403, `{"error":"invalid_grant"}`, true},
		{"rate limited", 429, `{"error":"invalid_grant"}`, true},
		{"temporary", 503, `{"error":"invalid_grant"}`, true},
		{"network", 0, "", true},
		{"refresh works", 200, `{"access_token":"fresh","refresh_token":"next","expires_in":3600}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newService(nil)
			k := optedCredential()
			if !tc.opt {
				k.Login = nil
			}
			raw, _ := json.Marshal(k)
			var doc object
			_ = json.Unmarshal(raw, &doc)
			doc["password"] = "legacy"
			raw, _ = json.Marshal(doc)
			s.console.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/oauth2/token" || r.FormValue("grant_type") != "refresh_token" {
					t.Fatal("unexpected password login")
				}
				if tc.httpCode == 0 {
					return nil, errors.New("fixture-secret")
				}
				return response(tc.httpCode, tc.body), nil
			})
			out, e := s.refreshConsole(api.AuthRefreshRequest{StorageJSON: raw}, k)
			if e != nil || out.Auth.Disabled {
				t.Fatal("inference isolation")
			}
			meta, _ := json.Marshal(out.Auth.Metadata)
			if strings.Contains(string(meta), "fixture-secret") {
				t.Fatal("metadata leak")
			}
			if k2, _ := parse(out.Auth.StorageJSON); k2.Login.active() != tc.opt {
				t.Fatal("consent changed")
			}
		})
	}
}
func TestRefreshFallback(t *testing.T) {
	for _, tc := range []struct {
		sub  string
		code int
		ok   bool
	}{{"same", 200, true}, {"different", 200, false}, {"same", 401, false}} {
		s := newService(nil)
		k := optedCredential()
		var calls atomic.Int32
		mockReauth(t, s, tc.sub, tc.code, &calls)
		raw, _ := json.Marshal(k)
		var wg sync.WaitGroup
		for i := 0; i < 5; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, e := s.refreshConsole(api.AuthRefreshRequest{StorageJSON: raw}, k)
				if e != nil || r.Auth.Disabled {
					t.Error("unavailable credential")
					return
				}
				updated, err := parse(r.Auth.StorageJSON)
				if err != nil || updated.Key != k.Key || updated.Note != k.Note || updated.Login.active() != tc.ok || (updated.Console.Refresh == "new-grant") != tc.ok {
					t.Error("wrong persisted state")
					return
				}
				if !tc.ok {
					if r.Auth.Metadata["quota_refresh_error"] != errAutoStopped.Error() || strings.Contains(string(r.Auth.StorageJSON), "fixture-secret") {
						t.Error("failure did not revoke opt-in")
					}
				}
			}()
		}
		wg.Wait()
		if calls.Load() != 1 {
			t.Fatal("duplicate password login", calls.Load())
		}
	}
}
func TestQuotaFallbackAndOptOut(t *testing.T) {
	for _, code := range []int{200, 401} {
		s := newService(nil)
		k := optedCredential()
		k.Console.Refresh = ""
		var calls atomic.Int32
		mockReauth(t, s, "same", code, &calls)
		raw, _ := json.Marshal(k)
		f := api.HostAuthGetResponse{Name: "existing.json", AuthIndex: "idx", JSON: raw}
		c := client{host: func(m string, b []byte) ([]byte, error) {
			switch m {
			case abi.MethodHostAuthList:
				return reply(object{"files": []api.HostAuthFileEntry{{ID: "id", Provider: provider, AuthIndex: "idx"}}})
			case abi.MethodHostAuthGet:
				return reply(f)
			case abi.MethodHostAuthSave:
				var q api.HostAuthSaveRequest
				if json.Unmarshal(b, &q) != nil || q.Name != f.Name {
					t.Fatal("bad target")
				}
				f.JSON = q.JSON
				return reply(api.HostAuthSaveResponse{Name: f.Name})
			}
			t.Fatal(m)
			return nil, nil
		}}
		r := s.relink(c, api.ManagementRequest{Path: "/sensenova/relink", Method: "POST", Body: []byte(`{"action":"list"}`)})
		if !strings.Contains(string(r.Body), `"saved_password":true`) || strings.Contains(string(r.Body), "fixture-") {
			t.Fatal("relink list")
		}
		_, err := s.quota(c, k, "idx")
		if (err == nil) != (code == 200) || calls.Load() != 1 {
			t.Fatal("fallback failed", err)
		}
		after, _ := parse(f.JSON)
		if after.Login.active() != (code == 200) {
			t.Fatal("wrong saved credentials")
		}
		if code == 200 {
			s.lastAttempt = time.Time{}
			b, _ := json.Marshal(object{"action": "login", "index": "idx", "revision": linkRevision(f), "account": "fixture-user", "password": "fixture-secret", "save_password": false})
			res := s.relink(c, api.ManagementRequest{Path: "/sensenova/relink", Method: "POST", Body: b})
			if res.StatusCode != 200 {
				t.Fatal("relink failed", res.StatusCode)
			}
		}
		if strings.Contains(string(f.JSON), "console_login") {
			t.Fatal("failed to remove saved login")
		}
		s.host = c.host
		out, e := s.refreshConsole(api.AuthRefreshRequest{AuthID: "id", StorageJSON: raw}, k)
		if e != nil || string(out.Auth.StorageJSON) != string(f.JSON) {
			t.Fatal("stale refresh undid opt-out")
		}
	}
}
