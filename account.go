package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func contains(a []string, value string) bool {
	for _, x := range a {
		if x == value {
			return true
		}
	}
	return false
}

// The catalog does not specify effort levels. Only advertise documented Chat
// controls; never infer them from a model family or a user-defined alias.
func thinkingFor(id string) *api.ThinkingSupport {
	switch id {
	case "sensenova-6.9-flash", "deepseek-flash":
		// CPA validates same-protocol requests before dispatch, including aliases.
		levels := []string{"minimal", "low", "medium", "high", "xhigh", "max"}
		if id == "deepseek-flash" {
			levels = append(levels, "ultra")
		}
		return &api.ThinkingSupport{ZeroAllowed: true, Levels: levels}
	case "sensenova-6.8-flash-lite":
		return &api.ThinkingSupport{ZeroAllowed: true, Levels: []string{"low", "medium", "high", "max"}}
	case "glm-5.3":
		return &api.ThinkingSupport{Levels: []string{"low", "high", "max"}}
	}
	return nil
}

func (c client) models(k credential) (api.ModelResponse, error) {
	out := api.ModelResponse{Provider: provider, Models: []api.ModelInfo{}}
	if k.Disabled {
		return out, nil
	}
	var res api.HTTPResponse
	if err := c.call(abi.MethodHostHTTPDo, c.request(gateway+"/models", k.Key, nil), &res); err != nil {
		return out, err
	}
	if err := status(res.StatusCode, res.Headers); err != nil {
		return out, err
	}
	var catalog struct {
		Data []struct {
			ID         string
			Created    int64
			Businesses []string
			Input      []string `json:"input_modalities"`
			Output     []string `json:"output_modalities"`
			Context    int64    `json:"context_length"`
			Max        int64    `json:"max_output_length"`
		}
	}
	if json.Unmarshal(res.Body, &catalog) != nil {
		return out, errors.New("invalid model catalog")
	}
	seen := map[string]bool{}
	for _, m := range catalog.Data {
		m.ID = strings.TrimSpace(m.ID)
		if m.ID == "" || seen[m.ID] || !contains(m.Businesses, "tokenplan") {
			continue
		}
		info := api.ModelInfo{ID: m.ID, DisplayName: m.ID, Name: m.ID, Object: "model", Created: m.Created, OwnedBy: provider, SupportedInputModalities: m.Input}
		switch {
		case contains(m.Output, "text"):
			// One upstream ID has one CPA type. Mixed output is not proof of an Images endpoint.
			info.Type = "sensenova"
			info.SupportedOutputModalities = []string{"text"}
			info.SupportedGenerationMethods = []string{"chat"}
			info.ContextLength = max(m.Context, 0)
			info.MaxCompletionTokens = max(m.Max, 0)
			info.OutputTokenLimit = info.MaxCompletionTokens
			info.SupportedParameters = []string{"tools", "tool_choice", "stream", "max_tokens", "temperature", "top_p"}
			info.Thinking = thinkingFor(m.ID)
			if info.Thinking != nil {
				info.SupportedParameters = append(info.SupportedParameters, "reasoning_effort")
			}
		case len(m.Output) == 1 && m.Output[0] == "image":
			info.Type = "openai-image"
			info.SupportedOutputModalities = m.Output
			info.SupportedParameters = []string{"prompt", "n", "size", "response_format", "output_format", "watermark", "prompt_extend", "self_correction"}
			if contains(m.Input, "text") || len(m.Input) == 0 {
				info.SupportedGenerationMethods = append(info.SupportedGenerationMethods, "images/generations")
			}
			if contains(m.Input, "image") {
				info.SupportedGenerationMethods = append(info.SupportedGenerationMethods, "images/edits")
				info.SupportedParameters = append(info.SupportedParameters, "images")
			}
			if len(info.SupportedGenerationMethods) == 0 {
				continue
			}
		default:
			continue
		}
		seen[m.ID] = true
		out.Models = append(out.Models, info)
	}
	if len(out.Models) == 0 {
		return out, errors.New("无可用 Token Plan 模型")
	}
	return out, nil
}

type window struct {
	Remaining json.Number `json:"remaining"`
	Limit     json.Number `json:"limit"`
	Reset     json.Number `json:"reset_at"`
}
type pool struct {
	Type  string `json:"pool_type"`
	Short window `json:"window_5h"`
	Week  window `json:"window_7d"`
}

func formatPoints(n float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", n), "0"), ".")
}

func (w window) bucket(period, label string) (api.QuotaBucket, bool) {
	n, e := w.Remaining.Float64()
	limit, f := w.Limit.Float64()
	if e != nil || f != nil || limit <= 0 || n < 0 || n > limit || math.IsInf(limit, 0) {
		return api.QuotaBucket{}, false
	}
	b := api.QuotaBucket{Window: period, Description: fmt.Sprintf("%s · %s / %s 积分", label, formatPoints(n), formatPoints(limit)), RemainingFraction: n / limit}
	if ts, err := w.Reset.Int64(); err == nil && ts > 0 && ts < 253402300800 {
		b.ResetTime = time.Unix(ts, 0).UTC().Format(time.RFC3339)
	}
	return b, true
}
func (c console) readPoolBody(ctx context.Context, g *grant) ([]byte, error) {
	code, _, body, err := request(ctx, c.client(), poolURL, "", nil, g.Access)
	if err != nil {
		return nil, err
	}
	if code == 401 {
		return nil, errUnauthorized
	}
	if code != 200 {
		return nil, fmt.Errorf("商汤积分查询 HTTP %d", code)
	}
	return body, nil
}
func (c console) readQuota(g *grant) (api.QuotaFetchResponse, error) {
	var out api.QuotaFetchResponse
	body, err := c.readPoolBody(context.Background(), g)
	if err != nil {
		return out, err
	}
	return parseQuota(body)
}
func (c console) readPools(ctx context.Context, g *grant) ([]pool, error) {
	body, err := c.readPoolBody(ctx, g)
	if err != nil {
		return nil, err
	}
	var in struct {
		Pools []pool `json:"pools"`
	}
	if json.Unmarshal(body, &in) != nil || len(in.Pools) > 16 {
		return nil, errors.New("商汤积分响应格式异常")
	}
	return in.Pools, nil
}

const (
	quotaCooldownGrace = 5 * time.Second
	quotaCooldownMax   = 7*24*time.Hour + time.Hour
)

type poolState struct {
	exhausted bool
	ready     time.Time
	known     bool
}

// exhaustedReset reports whether a window is exhausted and when it resets.
// known is false when a window is unreadable or exhausted without a usable reset.
func (w window) exhaustedReset(now time.Time) (exhausted bool, ready time.Time, known bool) {
	n, e1 := w.Remaining.Float64()
	limit, e2 := w.Limit.Float64()
	if e1 != nil || e2 != nil || limit <= 0 || n < 0 || n > limit {
		return false, time.Time{}, false
	}
	if n > 0 {
		return false, time.Time{}, true
	}
	ts, e := w.Reset.Int64()
	if e != nil || ts <= 0 || ts >= 253402300800 {
		return true, time.Time{}, false
	}
	t := time.Unix(ts, 0)
	if !t.After(now) {
		return false, time.Time{}, true
	}
	return true, t, true
}

func (p pool) state(now time.Time) poolState {
	st := poolState{known: true}
	for _, w := range []window{p.Short, p.Week} {
		exhausted, ready, known := w.exhaustedReset(now)
		if !exhausted {
			continue
		}
		st.exhausted = true
		if !known {
			st.known = false
			return st
		}
		if st.ready.IsZero() || ready.After(st.ready) {
			st.ready = ready
		}
	}
	return st
}

func isFlashLiteModel(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.HasPrefix(name, "sensenova-") && strings.HasSuffix(name, "-flash-lite")
}

// cooldownSecondsForModel derives a quota-based cooldown from the pool(s) that
// actually serve the model. Flash-Lite first spends its dedicated pool and falls
// back to general points, so it only has a pool-wide quota block when both pools
// are exhausted; general models only use the general pool.
func cooldownSecondsForModel(pools []pool, model string, now time.Time) int {
	states := map[string]poolState{}
	for _, p := range pools {
		if p.Type == "default" || p.Type == "dedicated" {
			states[p.Type] = p.state(now)
		}
	}
	var until time.Time
	if isFlashLiteModel(model) {
		def, okDef := states["default"]
		ded, okDed := states["dedicated"]
		if okDef && okDed && def.exhausted && ded.exhausted {
			for _, st := range []poolState{def, ded} {
				if st.known && st.ready.After(now) && (until.IsZero() || st.ready.Before(until)) {
					until = st.ready
				}
			}
		}
	} else if def, ok := states["default"]; ok && def.exhausted && def.known && def.ready.After(now) {
		until = def.ready
	}
	if until.IsZero() {
		return 0
	}
	d := until.Sub(now) + quotaCooldownGrace
	if d > quotaCooldownMax {
		d = quotaCooldownMax
	}
	return int(math.Ceil(d.Seconds()))
}
func parseQuota(body []byte) (api.QuotaFetchResponse, error) {
	var out api.QuotaFetchResponse
	var in struct {
		Plan struct {
			Name string
			Type string
		}
		Pools []pool
	}
	if json.Unmarshal(body, &in) != nil || len(in.Pools) > 16 {
		return out, errors.New("商汤积分响应格式异常")
	}
	if in.Plan.Name == "" {
		in.Plan.Name = "Token Plan"
	}
	out.Subscription = &api.QuotaSubscription{Plan: in.Plan.Name, TierName: in.Plan.Name, TierID: in.Plan.Type}
	for _, p := range in.Pools {
		name := map[string]string{"default": "通用积分", "dedicated": "Flash-Lite 专属积分"}[p.Type]
		if name == "" {
			continue
		}
		g := api.QuotaGroup{DisplayName: name}
		if b, ok := p.Short.bucket("5h", "5 小时"); ok {
			g.Buckets = append(g.Buckets, b)
		}
		if b, ok := p.Week.bucket("weekly", "7 天"); ok {
			g.Buckets = append(g.Buckets, b)
		}
		if len(g.Buckets) > 0 {
			out.Groups = append(out.Groups, g)
		}
	}

	if len(out.Groups) == 0 {
		return out, errors.New("商汤未返回可用的积分窗口")
	}
	return out, nil
}

// Quota reads retain a lazy recovery path even if background refresh is off.
func (s *service) quota(c client, k credential, index string) (api.QuotaFetchResponse, error) {
	var empty api.QuotaFetchResponse
	if k.Console == nil {
		return empty, errors.New("未关联商汤控制台，请重新接入并勾选额度查询")
	}
	if k.Disabled {
		return empty, errors.New("凭据已禁用")
	}
	rejected := false
	if k.Console.Expires > time.Now().Unix()+120 || k.Console.Refresh == "" && k.Console.Expires > time.Now().Unix() {
		q, err := s.console.readQuota(k.Console)
		if !errors.Is(err, errUnauthorized) {
			return q, err
		}
		rejected = true
	}
	// Read the latest file under the lock so parallel checks never reuse a rotated token.
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	var current api.HostAuthGetResponse
	if index == "" || c.call(abi.MethodHostAuthGet, object{"auth_index": index}, &current) != nil {
		return empty, errors.New("无法读取最新认证文件，未执行续期")
	}
	latest, err := parse(current.JSON)
	if err != nil || latest.Key != k.Key || latest.Disabled || latest.Console == nil {
		return empty, errors.New("商汤认证文件已变更、禁用或缺少控制台授权，请刷新账号列表")
	}
	if latest.Console.Access != k.Console.Access && latest.Console.Expires > time.Now().Unix()+120 {
		return s.console.readQuota(latest.Console)
	}
	if current.Name == "" {
		return empty, errors.New("商汤认证文件缺少文件名，未执行续期")
	}
	next, err := s.rotate(latest, rejected && latest.Console.Access == k.Console.Access)
	if err != nil {
		if errors.Is(err, errAutoStopped) && latest.Login.active() {
			if c.call(abi.MethodHostAuthSave, object{"name": current.Name, "json": json.RawMessage(stoppedLogin(current.JSON))}, nil) != nil {
				return empty, errors.New("自动重登失败且无法保存停用状态，请手动重新关联控制台")
			}
		}
		return empty, err
	}
	raw, err := updatedGrant(current.JSON, next)
	if err != nil {
		return empty, err
	}
	if c.call(abi.MethodHostAuthSave, object{"name": current.Name, "json": json.RawMessage(raw)}, nil) != nil {
		return empty, errors.New("商汤授权续期未能保存，请重新接入")
	}
	return s.console.readQuota(next)
}
