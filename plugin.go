package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	provider = "sensenova-token-plan"
	pluginID = "provider-" + provider
	gateway  = "https://token.sensenova.cn/v1"
)

var (
	//go:embed assets/logo.png
	logo []byte
	//go:embed assets/oauth.png
	oauthLogo []byte
	// logoURL is the framed plugin icon; CPAMC fills its plugin tile with it.
	logoURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(logo)
	// oauthLogoURL is the frameless mark; CPAMC frames OAuth login icons itself.
	oauthLogoURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(oauthLogo)
)

type object = map[string]any
type hostFunc func(string, []byte) ([]byte, error)
type service struct {
	host        hostFunc
	mu          sync.Mutex
	pending     map[string]*login
	console     console
	quotaMu     sync.Mutex
	rotations   map[[32]byte]rotation
	lastAttempt time.Time
}

func newService(host hostFunc) *service {
	return &service{host: host, pending: make(map[string]*login)}
}
func (s *service) Close() { s.mu.Lock(); defer s.mu.Unlock(); clear(s.pending) }

func (s *service) Call(method string, raw []byte) []byte {
	result, err := s.dispatch(method, raw)
	if err != nil {
		var detail *abi.Error
		if !errors.As(err, &detail) {
			return failure("sensenova_error", err.Error())
		}
		b, _ := json.Marshal(abi.Envelope{Error: detail})
		return b
	}
	b, err := json.Marshal(object{"ok": true, "result": result})
	if err != nil {
		return failure("encode", "invalid plugin response")
	}
	return b
}

func (s *service) dispatch(method string, raw []byte) (any, error) {
	var meta struct {
		Callback string `json:"host_callback_id"`
		Stream   string `json:"stream_id"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &meta) != nil {
		return nil, errors.New("invalid RPC request")
	}
	c := client{s.host, meta.Callback}
	switch method {
	case abi.MethodPluginRegister, abi.MethodPluginReconfigure:
		formats := []string{"chat-completions", "openai-image"}
		return object{"schema_version": abi.SchemaVersion, "metadata": api.Metadata{Name: "SenseNova Token Plan Provider", Version: version, Author: "XiaoXi", GitHubRepository: "https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-sensenova-token-plan", Logo: logoURL}, "capabilities": object{
			"management_api": true, "auth_provider": true, "model_provider": true, "quota_provider": true, "executor": true, "executor_model_scope": api.ExecutorModelScopeOAuth, "executor_input_formats": formats, "executor_output_formats": formats,
		}}, nil
	case abi.MethodPluginQuiesce:
		return object{"quiesced": true}, nil
	case abi.MethodPluginShutdown:
		s.Close()
		return object{"shutdown": true}, nil
	case abi.MethodAuthIdentifier, abi.MethodExecutorIdentifier, abi.MethodQuotaIdentifier:
		return object{"identifier": provider, "identifiers": []string{provider}, "credential_providers": []string{provider}, "entries": []api.AuthProviderEntry{{Identifier: provider, Name: "SenseNova Token Plan", Logo: oauthLogoURL}}}, nil
	case abi.MethodManagementRegister:
		return object{"resources": []api.ResourceRoute{{Path: "connect"}, {Path: "relink", Menu: "商汤 · 控制台授权", Description: "查看授权状态并重新关联控制台"}}, "routes": []api.ManagementRoute{{Method: "POST", Path: "sensenova/connect"}, {Method: "POST", Path: "sensenova/relink"}}}, nil
	case abi.MethodManagementHandle:
		var r api.ManagementRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if strings.HasSuffix(r.Path, "/relink") {
			return s.relink(c, r), nil
		}
		return s.manage(c, r)
	case abi.MethodAuthLoginStart:
		return s.start(raw)
	case abi.MethodAuthLoginPoll:
		var r api.AuthLoginPollRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return s.poll(r.State)
	case abi.MethodAuthParse:
		var r api.AuthParseRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		k, err := parse(r.RawJSON)
		if err != nil {
			return api.AuthParseResponse{}, nil
		}
		return api.AuthParseResponse{Handled: true, Auth: k.auth(r.RawJSON, r.FileName)}, nil
	case abi.MethodAuthRefresh:
		var r api.AuthRefreshRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		k, err := parse(r.StorageJSON)
		if err != nil {
			return nil, err
		}
		if k.Console != nil {
			return s.refreshConsole(r, k)
		}
		if _, err = c.models(k); err != nil {
			return nil, err
		}
		a := k.auth(r.StorageJSON, "")
		if r.AuthID != "" {
			a.ID = r.AuthID
		}
		return api.AuthRefreshResponse{Auth: a, NextRefreshAfter: a.NextRefreshAfter}, nil
	case abi.MethodModelStatic:
		return api.ModelResponse{Provider: provider, Models: []api.ModelInfo{}}, nil
	case abi.MethodModelForAuth:
		var r api.AuthModelRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.AuthProvider != "" && r.AuthProvider != provider {
			return api.ModelResponse{}, nil
		}
		k, err := parse(r.StorageJSON)
		if err != nil {
			return nil, err
		}
		return c.models(k)
	case abi.MethodQuotaDescribe:
		return api.QuotaDescribeResponse{DisplayName: "SenseNova Token Plan", SupportedProviders: []string{provider}}, nil
	case abi.MethodQuotaFetch:
		var r api.QuotaFetchRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		k, err := parse(r.StorageJSON)
		if err != nil {
			return nil, err
		}
		return s.quota(c, k, r.AuthIndex)
	case abi.MethodExecutorExecute, abi.MethodExecutorExecuteStream:
		var r api.ExecutorRequest
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return s.execute(c, r, meta.Stream, method == abi.MethodExecutorExecuteStream)
	default:
		return nil, abi.NewError("unsupported_method", "unsupported SenseNova method", 501)
	}
}

type client struct {
	host     hostFunc
	callback string
}

func (c client) call(method string, in object, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	raw, err := c.host(method, b)
	var env abi.Envelope
	if err != nil || json.Unmarshal(raw, &env) != nil || !env.OK {
		return fmt.Errorf("CPA %s failed", method)
	}
	if out != nil && json.Unmarshal(env.Result, out) != nil {
		return fmt.Errorf("invalid CPA %s response", method)
	}
	return nil
}

func (c client) request(target, key string, body []byte) object {
	hdr := http.Header{"Accept": {"application/json"}, "User-Agent": {"cpa-sensenova-token-plan/" + version}}
	if key != "" {
		hdr.Set("Authorization", "Bearer "+key)
	}
	method := "GET"
	if body != nil {
		method = "POST"
		hdr.Set("Content-Type", "application/json")
	}
	return object{"host_callback_id": c.callback, "url": target, "method": method, "headers": hdr, "body": body}
}

func status(code int, headers http.Header) error {
	if code >= 200 && code < 300 {
		return nil
	}
	e := abi.NewError("sensenova_http", fmt.Sprintf("SenseNova HTTP %d", code), code)
	e.Retryable = code == 429 || code >= 500
	if n, err := strconv.Atoi(headers.Get("Retry-After")); err == nil && n > 0 {
		e.RetryAfterSeconds = n
	}
	return e
}
