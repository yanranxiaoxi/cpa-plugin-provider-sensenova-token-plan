package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const fixture = `{"type":"sensenova-token-plan","api_key":"runtime-fixture"}`

func TestLoginOnceAndCatalog(t *testing.T) {
	t.Setenv("CPA_ORIGIN", "")
	s := mock(t, func(r api.HTTPRequest) string {
		if r.URL != gateway+"/models" || r.Headers.Get("Authorization") != "Bearer sk-fixture" {
			t.Fatal("bad catalog request")
		}
		return `{"data":[{"id":"m","businesses":["tokenplan"],"output_modalities":["text"]},{"id":"picture","businesses":["tokenplan"],"output_modalities":["image"]},{"id":"paid","businesses":["metered"],"output_modalities":["text"]}]}`
	})
	l := rpc[api.AuthLoginStartResponse](t, s, abi.MethodAuthLoginStart, api.AuthLoginStartRequest{Provider: provider})
	if !strings.Contains(l.URL, "?state="+l.State) {
		t.Fatal("expected state query")
	}
	data, _ := json.Marshal(object{"key": "sk-fixture", "state": l.State})
	for _, code := range []int{200, 409} {
		r := rpc[api.ManagementResponse](t, s, abi.MethodManagementHandle, api.ManagementRequest{Method: "POST", Path: "/sensenova/connect", Body: data})
		if r.StatusCode != code || bytes.Contains(r.Body, []byte("sk-fixture")) {
			t.Fatal("invalid response")
		}
	}
	a := rpc[api.AuthLoginPollResponse](t, s, abi.MethodAuthLoginPoll, api.AuthLoginPollRequest{State: l.State})
	if a.Status != api.AuthLoginStatusSuccess {
		t.Fatal("not authorized")
	}
	models := rpc[api.ModelResponse](t, s, abi.MethodModelForAuth, api.AuthModelRequest{StorageJSON: a.Auth.StorageJSON})
	if len(models.Models) != 2 || models.Models[0].ID != "m" || models.Models[0].Type != "chat" || models.Models[1].ID != "picture" || models.Models[1].Type != "openai-image" {
		t.Fatal("invalid filtering")
	}
	if rpc[api.AuthLoginPollResponse](t, s, abi.MethodAuthLoginPoll, api.AuthLoginPollRequest{State: l.State}).Status != api.AuthLoginStatusError {
		t.Fatal("replay")
	}
}

func TestQuotaWindows(t *testing.T) {
	s := newService(nil)
	k, _ := parse([]byte(fixture))
	if _, err := s.quota(client{}, k, ""); err == nil {
		t.Fatal("fabricated quota")
	}
	raw := []byte(`{"id":"` + k.id() + `","pools":[{"pool_type":"default","window_5h":{"limit":120000,"remaining":120000,"reset_at":1797891095},"window_7d":{"limit":"1200000","remaining":"0"}},{"pool_type":"dedicated","window_5h":{"limit":20,"remaining":10},"window_7d":{"limit":200,"remaining":150}}]}`)
	q, err := parseQuota(raw)
	if err != nil || len(q.Groups) != 2 {
		t.Fatal("missing groups")
	}
	for _, g := range q.Groups {
		if len(g.Buckets) != 2 || g.Buckets[0].Window != "5h" || g.Buckets[1].Window != "weekly" {
			t.Fatal("missing period")
		}
	}
	if q.Groups[0].Buckets[1].RemainingFraction != 0 || q.Groups[1].Buckets[1].RemainingFraction != 0.75 || q.Groups[0].Buckets[0].ResetTime != "2026-12-21T22:11:35Z" {
		t.Fatal("bad fraction or reset")
	}
}

func reply(v any) ([]byte, error) { return json.Marshal(object{"ok": true, "result": v}) }
func rpc[T any](t *testing.T, s *service, method string, input any) T {
	t.Helper()
	b, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var env abi.Envelope
	var out T
	if err = json.Unmarshal(s.Call(method, b), &env); err != nil || !env.OK {
		t.Fatalf("%s: %v %v", method, err, env.Error)
	}
	if err = json.Unmarshal(env.Result, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func mock(t *testing.T, fn func(api.HTTPRequest) string) *service {
	return newService(func(method string, b []byte) ([]byte, error) {
		var req api.HTTPRequest
		if method != abi.MethodHostHTTPDo || json.Unmarshal(b, &req) != nil {
			t.Fatal(method)
		}
		return reply(api.HTTPResponse{StatusCode: 200, Body: []byte(fn(req))})
	})
}

func TestProviderIdentity(t *testing.T) {
	s := newService(nil)
	for _, method := range []string{abi.MethodAuthIdentifier, abi.MethodExecutorIdentifier, abi.MethodQuotaIdentifier} {
		got := rpc[struct{ Identifier string }](t, s, method, object{})
		if got.Identifier != "sensenova-token-plan" {
			t.Fatalf("%s: %q", method, got.Identifier)
		}
	}
	k, err := parse([]byte(fixture))
	if err != nil || !strings.HasPrefix(k.auth([]byte(fixture), "").FileName, "sensenova-token-plan-") {
		t.Fatal("invalid SenseNova Token Plan credential identity")
	}
}

func TestChatAndRateLimit(t *testing.T) {
	s := mock(t, func(r api.HTTPRequest) string {
		if r.URL != gateway+"/chat/completions" || !bytes.Contains(r.Body, []byte(`"model":"m"`)) || !bytes.Contains(r.Body, []byte(`"tools"`)) || r.Headers.Get("Authorization") != "Bearer runtime-fixture" {
			t.Fatal("wrong model, credentials or tools")
		}
		return `{"choices":[]}`
	})
	req := api.ExecutorRequest{StorageJSON: []byte(fixture), Model: "m", Payload: []byte(`{"model":"alias","tools":[]}`)}
	rpc[api.ExecutorResponse](t, s, abi.MethodExecutorExecute, req)
	s.host = func(string, []byte) ([]byte, error) {
		return reply(api.HTTPResponse{StatusCode: 429, Headers: http.Header{"Retry-After": {"30"}}, Body: []byte("sensitive")})
	}
	b, _ := json.Marshal(req)
	res := s.Call(abi.MethodExecutorExecute, b)
	var env abi.Envelope
	if json.Unmarshal(res, &env) != nil || env.Error == nil || env.Error.HTTPStatus != 429 || env.Error.RetryAfterSeconds != 30 || bytes.Contains(res, []byte("sensitive")) {
		t.Fatal("bad error mapping")
	}
}

func TestStreamBoundaries(t *testing.T) {
	var out strings.Builder
	chunks := []string{"da", "ta: {\"ok\":true}\r\n\r\ndata: [DO", "NE]\n\n"}
	closed := false
	c := client{host: func(method string, raw []byte) ([]byte, error) {
		var r struct {
			Payload []byte
			Error   string
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		switch method {
		case abi.MethodHostHTTPStreamRead:
			part := chunks[0]
			chunks = chunks[1:]
			return reply(object{"payload": []byte(part)})
		case abi.MethodHostStreamEmit:
			out.Write(r.Payload)
		case abi.MethodHostStreamClose:
			closed = r.Error == ""
		case abi.MethodHostHTTPStreamClose:
		default:
			t.Fatal(method)
		}
		return reply(object{})
	}}
	c.pipe("in", "out")
	if !closed || out.String() != "data: {\"ok\":true}\n\ndata: [DONE]\n\n" {
		t.Fatal(out.String())
	}
}

func TestRegistrationLogo(t *testing.T) {
	reg := rpc[struct {
		Metadata api.Metadata `json:"metadata"`
	}](t, newService(nil), abi.MethodPluginRegister, object{})
	if !strings.HasPrefix(reg.Metadata.Logo, "data:image/png;base64,iVBORw0KGgo") {
		t.Fatal("plugin logo must be an embedded PNG data URL")
	}
}

func TestOAuthEntryUsesFramelessLogo(t *testing.T) {
	id := rpc[struct {
		Entries []api.AuthProviderEntry `json:"entries"`
	}](t, newService(nil), abi.MethodAuthIdentifier, object{})
	if len(id.Entries) != 1 || !strings.HasPrefix(id.Entries[0].Logo, "data:image/png;base64,") || id.Entries[0].Logo == logoURL {
		t.Fatal("OAuth entry must use its own frameless logo")
	}
}

func TestLoginLinkOrigin(t *testing.T) {
	path := "v0/resource/plugins/" + pluginID + "/connect?state="
	for origin, want := range map[string]string{"": path, "http://192.0.2.10:8317/": "http://192.0.2.10:8317/" + path} {
		t.Setenv("CPA_ORIGIN", origin)
		l := rpc[api.AuthLoginStartResponse](t, newService(nil), abi.MethodAuthLoginStart, api.AuthLoginStartRequest{Provider: provider})
		if l.URL != want+l.State {
			t.Fatal(l.URL)
		}
	}
}

func TestImageGenerationForwarding(t *testing.T) {
	saw := false
	s := mock(t, func(r api.HTTPRequest) string {
		if r.URL != gateway+"/images/generations" || r.Headers.Get("Authorization") != "Bearer runtime-fixture" {
			t.Fatal("bad image request")
		}
		if !bytes.Contains(r.Body, []byte(`"model":"sensenova-u1.6-lite"`)) || !bytes.Contains(r.Body, []byte(`"prompt":"cat"`)) {
			t.Fatal("image payload lost")
		}
		saw = true
		return `{"created":1,"data":[{"url":"https://example.com/a.png"}],"size":"2048x2048","output_format":"png"}`
	})
	req := api.ExecutorRequest{StorageJSON: []byte(fixture), Model: "sensenova-u1.6-lite", Format: "openai-image", SourceFormat: "openai-image", Metadata: object{"request_path": "/v1/images/generations"}, Payload: []byte(`{"model":"sensenova-u1.6-lite","prompt":"cat","response_format":"url"}`)}
	out := rpc[api.ExecutorResponse](t, s, abi.MethodExecutorExecute, req)
	if !saw || !bytes.Contains(out.Payload, []byte(`"url"`)) {
		t.Fatal("image response not forwarded")
	}
}

func TestMultipartImageEditConversion(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("prompt", "edit cat")
	_ = writer.WriteField("response_format", "url")
	_ = writer.WriteField("watermark", "false")
	part, _ := writer.CreateFormFile("image", "a.png")
	_, _ = part.Write([]byte("png-bytes"))
	_ = writer.Close()
	req := api.ExecutorRequest{Model: "sensenova-u1.6-lite", Headers: http.Header{"Content-Type": {writer.FormDataContentType()}}}
	raw, err := normalizeImageEditsPayload(req, body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc["model"] != "sensenova-u1.6-lite" || doc["prompt"] != "edit cat" || doc["response_format"] != "url" || doc["watermark"] != false {
		t.Fatalf("bad edit payload %s", raw)
	}
	images, _ := doc["images"].([]any)
	if len(images) != 1 || !strings.HasPrefix(images[0].(map[string]any)["image_url"].(string), "data:application/octet-stream;base64,") {
		t.Fatalf("bad images %s", raw)
	}
}

func TestConnectPageUsesManagementPassword(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "test-admin-pass")
	s := newService(nil)
	start := rpc[api.AuthLoginStartResponse](t, s, abi.MethodAuthLoginStart, api.AuthLoginStartRequest{Provider: provider})
	body, _ := json.Marshal(start)
	var st api.AuthLoginStartResponse
	_ = json.Unmarshal(body, &st)
	resAny, _ := s.manage(client{}, api.ManagementRequest{Method: "GET", Path: "/connect", Query: url.Values{"state": {st.State}}})
	res := resAny.(api.ManagementResponse)
	if res.StatusCode != 200 || !strings.Contains(string(res.Body), "test-admin-pass") || strings.Contains(string(res.Body), "__CPA_ADMIN_KEY_JSON__") {
		t.Fatalf("management key not injected: %d", res.StatusCode)
	}
	resAny, _ = s.manage(client{}, api.ManagementRequest{Method: "GET", Path: "/connect", Query: url.Values{"state": {"bad"}}})
	if resAny.(api.ManagementResponse).StatusCode != 403 || strings.Contains(string(resAny.(api.ManagementResponse).Body), "test-admin-pass") {
		t.Fatal("invalid state received management key")
	}
}
