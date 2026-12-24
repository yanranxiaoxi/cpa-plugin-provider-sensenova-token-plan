package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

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
	if len(models.Models) != 2 || models.Models[0].ID != "m" || models.Models[0].Type != "sensenova" || models.Models[1].ID != "picture" || models.Models[1].Type != "openai-image" {
		t.Fatal("invalid filtering")
	}
	if rpc[api.AuthLoginPollResponse](t, s, abi.MethodAuthLoginPoll, api.AuthLoginPollRequest{State: l.State}).Status != api.AuthLoginStatusError {
		t.Fatal("replay")
	}
}

func TestCatalogCapabilities(t *testing.T) {
	s := mock(t, func(api.HTTPRequest) string {
		return `{"data":[
			{"id":"sensenova-6.9-flash","created":123,"businesses":["tokenplan"],"input_modalities":["text","image"],"output_modalities":["text"],"context_length":9000,"max_output_length":2048},
			{"id":"mixed","businesses":["tokenplan"],"output_modalities":["text","image"]},
			{"id":"new-image","businesses":["tokenplan"],"input_modalities":["text","image"],"output_modalities":["image"]},
			{"id":"video","businesses":["tokenplan"],"output_modalities":["video"]},
			{"id":"speech","businesses":["tokenplan"],"output_modalities":["audio"]}]}`
	})
	models := rpc[api.ModelResponse](t, s, abi.MethodModelForAuth, api.AuthModelRequest{StorageJSON: []byte(fixture)}).Models
	if len(models) != 3 {
		t.Fatal(models)
	}
	chat, mixed, image := models[0], models[1], models[2]
	if chat.Created != 123 || chat.ContextLength != 9000 || chat.MaxCompletionTokens != 2048 || chat.Thinking == nil || !chat.Thinking.ZeroAllowed || !contains(chat.SupportedParameters, "reasoning_effort") {
		t.Fatal(chat)
	}
	if mixed.Type != "sensenova" || mixed.Thinking != nil || strings.Join(mixed.SupportedOutputModalities, ",") != "text" {
		t.Fatal(mixed)
	}
	if image.Type != "openai-image" || image.Thinking != nil || strings.Join(image.SupportedGenerationMethods, ",") != "images/generations,images/edits" || contains(image.SupportedParameters, "stream") {
		t.Fatal(image)
	}
	if !contains(chat.Thinking.Levels, "medium") || !contains(thinkingFor("deepseek-flash").Levels, "ultra") || thinkingFor("glm-5.3").ZeroAllowed || !contains(thinkingFor("sensenova-6.8-flash-lite").Levels, "medium") {
		t.Fatal("wrong effort controls")
	}
}

func TestQuotaPointDisplay(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"1.1991607088e+06", "1199160.71"},
		{"1199991.0436", "1199991.04"},
		{"120000", "120000"},
		{"10.10", "10.1"},
		{"0.00001", "0"},
		{"0", "0"},
	} {
		w := window{Remaining: json.Number(tc.raw), Limit: "1200000"}
		b, ok := w.bucket("weekly", "7 天")
		n, _ := w.Remaining.Float64()
		if !ok || b.Description != "7 天 · "+tc.want+" / 1200000 积分" || b.RemainingFraction != n/1200000 {
			t.Errorf("%s: unexpected quota bucket %+v", tc.raw, b)
		}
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

func TestConnectPageAlwaysAsksForManagementKey(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "test-admin-pass")
	s := newService(nil)
	resAny, _ := s.manage(client{}, api.ManagementRequest{Method: "GET", Path: "/connect"})
	res := resAny.(api.ManagementResponse)
	if res.StatusCode != 200 || !strings.Contains(string(res.Body), `id="admin"`) || strings.Contains(string(res.Body), "test-admin-pass") || strings.Contains(string(res.Body), "__CPA_ADMIN_KEY_JSON__") {
		t.Fatalf("connect page should always ask for management key: %d", res.StatusCode)
	}
}

func TestFlashLitePoolCooldown(t *testing.T) {
	now := time.Now()
	win := func(remaining, limit float64, reset time.Time) window {
		return window{Remaining: json.Number(strconv.FormatFloat(remaining, 'f', -1, 64)), Limit: json.Number(strconv.FormatFloat(limit, 'f', -1, 64)), Reset: json.Number(strconv.FormatInt(reset.Unix(), 10))}
	}
	healthy := func(poolType string, limit float64) pool {
		return pool{Type: poolType, Short: win(limit/2, limit, time.Time{}), Week: win(limit, limit*10, time.Time{})}
	}
	defaultExhausted := pool{Type: "default", Short: win(0, 120000, now.Add(300*time.Second)), Week: win(100, 1200000, time.Time{})}
	dedicatedExhausted := pool{Type: "dedicated", Short: win(0, 60000, now.Add(120*time.Second)), Week: win(100, 600000, time.Time{})}
	if !isFlashLiteModel("sensenova-6.8-flash-lite") || isFlashLiteModel("sensenova-6.9-flash") || isFlashLiteModel("sensenova-u1.6-lite") || isFlashLiteModel("kimi-k3") {
		t.Fatal("bad flash-lite model detection")
	}
	if got := cooldownSecondsForModel([]pool{defaultExhausted, healthy("dedicated", 60000)}, "sensenova-6.9-flash", now); got < 300 || got > 312 {
		t.Fatalf("general cooldown = %d", got)
	}
	if got := cooldownSecondsForModel([]pool{defaultExhausted, dedicatedExhausted}, "sensenova-6.8-flash-lite", now); got < 120 || got > 132 {
		t.Fatalf("flash-lite cooldown = %d, want earliest pool recovery", got)
	}
	if got := cooldownSecondsForModel([]pool{defaultExhausted, healthy("dedicated", 60000)}, "sensenova-6.8-flash-lite", now); got != 0 {
		t.Fatalf("flash-lite with healthy dedicated pool should not quota-cool: %d", got)
	}
	if got := cooldownSecondsForModel([]pool{healthy("default", 120000), dedicatedExhausted}, "sensenova-6.8-flash-lite", now); got != 0 {
		t.Fatalf("flash-lite with healthy general pool should not quota-cool: %d", got)
	}
}

func TestRateLimitUsesModelPoolReset(t *testing.T) {
	now := time.Now()
	resetDefault := now.Add(900 * time.Second).Unix()
	resetDedicated := now.Add(300 * time.Second).Unix()
	quotaBody := fmt.Sprintf(`{"pools":[{"pool_type":"default","window_5h":{"limit":120000,"remaining":0,"reset_at":%d},"window_7d":{"limit":1200000,"remaining":500}},{"pool_type":"dedicated","window_5h":{"limit":60000,"remaining":0,"reset_at":%d},"window_7d":{"limit":600000,"remaining":500}}]}`, resetDefault, resetDedicated)
	storage := fmt.Sprintf(`{"type":"sensenova-token-plan","api_key":"runtime-fixture","quota_auth":{"access_token":"quota-token","refresh_token":"r","expires_at":%d}}`, now.Add(time.Hour).Unix())
	for _, tc := range []struct {
		model string
		min   int
		max   int
	}{
		{"sensenova-6.8-flash-lite", 295, 320},
		{"sensenova-6.9-flash", 895, 920},
	} {
		t.Run(tc.model, func(t *testing.T) {
			s := newService(nil)
			s.console.transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != poolURL || req.Header.Get("Authorization") != "Bearer quota-token" {
					t.Fatal("bad quota lookup during 429")
				}
				return response(200, quotaBody), nil
			})
			s.host = func(method string, b []byte) ([]byte, error) {
				if method != abi.MethodHostHTTPDo {
					t.Fatal(method)
				}
				return reply(api.HTTPResponse{StatusCode: 429, Headers: http.Header{}, Body: []byte("quota_exceeded")})
			}
			req := api.ExecutorRequest{StorageJSON: []byte(storage), Model: tc.model, Payload: []byte(`{"model":"old"}`)}
			b, _ := json.Marshal(req)
			res := s.Call(abi.MethodExecutorExecute, b)
			var env abi.Envelope
			if json.Unmarshal(res, &env) != nil || env.Error == nil {
				t.Fatalf("expected 429 error, got %s", res)
			}
			if env.Error.HTTPStatus != 429 || bytes.Contains(res, []byte(`"credential_scoped":true`)) || env.Error.RetryAfterSeconds < tc.min || env.Error.RetryAfterSeconds > tc.max {
				t.Fatalf("unexpected error: %+v", env.Error)
			}
		})
	}
}
