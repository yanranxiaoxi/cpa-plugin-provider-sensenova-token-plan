package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRefreshFormAndReload(t *testing.T) {
	raw := []byte(linked)
	previous := "before"
	for n := 1; n <= 4; n++ {
		s := newService(nil)
		next := fmt.Sprintf("rt-%d", n)
		s.console.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != issuer+"/oauth2/token" || r.Method != "POST" || r.ParseForm() != nil || len(r.PostForm) != 3 || r.PostForm.Get("client_id") != "nova" || r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != previous {
				t.Fatal("unexpected renewal form")
			}
			return response(200, fmt.Sprintf(`{"access_token":"a-%d","refresh_token":%q,"expires_in":10800}`, n, next)), nil
		})
		k, err := parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.refreshConsole(api.AuthRefreshRequest{StorageJSON: raw}, k)
		if err != nil {
			t.Fatal(err)
		}
		raw = r.Auth.StorageJSON
		s.Close()
		var fields object
		k, err = parse(raw)
		if err != nil || json.Unmarshal(raw, &fields) != nil || fields["refresh_token"] != next || k.Console.Refresh != next || k.Key != "fixture" || fields["priority"] != float64(9) || k.Note != "keep" {
			t.Fatal("reload mismatch")
		}
		a := k.auth(raw, "existing.json")
		if dt := time.Until(a.NextRefreshAfter); dt < 177*time.Minute || dt > 179*time.Minute {
			t.Fatal("incorrect scheduling", dt)
		}
		previous = next
	}
}
func TestRelinkIsolation(t *testing.T) {
	s := newService(nil)
	defer s.Close()
	f := api.HostAuthGetResponse{Name: "custom.json", AuthIndex: "slot", JSON: json.RawMessage(linked)}
	saved := 0
	c := client{host: func(m string, b []byte) ([]byte, error) {
		switch m {
		case abi.MethodHostAuthList:
			return reply(object{"files": []api.HostAuthFileEntry{{Provider: provider, AuthIndex: "slot"}, {Provider: "other", AuthIndex: "foreign"}}})
		case abi.MethodHostAuthGet:
			return reply(f)
		case abi.MethodHostAuthSave:
			var a api.HostAuthSaveRequest
			if json.Unmarshal(b, &a) != nil || a.Name != f.Name {
				t.Fatal("file identity")
			}
			saved++
			f.JSON = a.JSON
			return reply(api.HostAuthSaveResponse{Name: f.Name})
		}
		t.Fatal(m)
		return nil, nil
	}}
	res := s.relink(c, api.ManagementRequest{Method: "POST", Path: "/sensenova/relink", Body: []byte(`{"action":"list"}`)})
	if res.StatusCode != 200 || strings.Contains(string(res.Body), "fixture") || strings.Contains(string(res.Body), "before") || strings.Contains(string(res.Body), "foreign") {
		t.Fatal("unsafe list")
	}
	k, _ := parse(f.JSON)
	rev := linkRevision(f)
	g := &grant{Access: "renewed", Refresh: "renewed-r", Expires: time.Now().Unix() + 3600}
	if err := s.replaceGrant(c, "slot", rev, k, g, nil); err != nil {
		t.Fatal(err)
	}
	if s.replaceGrant(c, "slot", rev, k, g, nil) == nil || saved != 1 {
		t.Fatal("stale snapshot accepted")
	}
	var fields object
	_ = json.Unmarshal(f.JSON, &fields)
	if fields["api_key"] != "fixture" || fields["priority"] != float64(9) || fields["note"] != "keep" || fields["refresh_token"] != g.Refresh {
		t.Fatal("lost original fields")
	}
	subject := func(v string) string {
		return "test." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"`+v+`"}`)) + ".test"
	}
	k.Console.Access = subject("old")
	g.Access = subject("new")
	if s.replaceGrant(c, "slot", linkRevision(f), k, g, nil) == nil || saved != 1 {
		t.Fatal("account switch accepted")
	}
}
