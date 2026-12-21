package main

import (
	"encoding/json"
	"errors"
	"fmt"
	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"math"
	"strings"
	"time"
)

func contains(a []string, value string) bool {
	for _, x := range a {
		if x == value {
			return true
		}
	}
	return false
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
		if m.ID == "" || seen[m.ID] || !contains(m.Businesses, "tokenplan") || !contains(m.Output, "text") {
			continue
		}
		seen[m.ID] = true
		out.Models = append(out.Models, api.ModelInfo{ID: m.ID, DisplayName: m.ID, Name: m.ID, Object: "model", Type: "chat", OwnedBy: provider, ContextLength: m.Context, MaxCompletionTokens: m.Max, OutputTokenLimit: m.Max, SupportedInputModalities: m.Input, SupportedOutputModalities: m.Output, SupportedParameters: []string{"tools", "tool_choice", "stream", "max_tokens", "temperature", "top_p"}})
	}
	if len(out.Models) == 0 {
		return out, errors.New("无可用 Token Plan 对话模型")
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
type snapshot struct {
	at     time.Time
	groups []api.QuotaGroup
}

func (w window) bucket(period, label string) (api.QuotaBucket, bool) {
	n, e := w.Remaining.Float64()
	limit, f := w.Limit.Float64()
	if e != nil || f != nil || limit <= 0 || n < 0 || n > limit || math.IsInf(limit, 0) {
		return api.QuotaBucket{}, false
	}
	b := api.QuotaBucket{Window: period, Description: fmt.Sprintf("%s · %g / %g 积分", label, n, limit), RemainingFraction: n / limit}
	if ts, err := w.Reset.Int64(); err == nil && ts > 0 && ts < 253402300800 {
		b.ResetTime = time.Unix(ts, 0).UTC().Format(time.RFC3339)
	}
	return b, true
}
func (s *service) syncQuota(body []byte) api.ManagementResponse {
	var in struct {
		ID    string
		Pools []pool
	}
	if json.Unmarshal(body, &in) != nil || !strings.HasPrefix(in.ID, provider+"-") || len(in.ID) != len(provider)+21 || len(in.Pools) > 16 {
		return result(400, "额度数据无效")
	}
	snap := snapshot{at: time.Now()}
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
			snap.groups = append(snap.groups, g)
		}
	}
	if len(snap.groups) == 0 {
		return result(422, "未收到可用积分窗口")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, old := range s.snapshots {
		if time.Since(old.at) > 10*time.Minute {
			delete(s.snapshots, id)
		}
	}
	s.snapshots[in.ID] = snap
	return result(200, "已同步")
}
func (s *service) quota(k credential) (api.QuotaFetchResponse, error) {
	s.mu.Lock()
	snap, ok := s.snapshots[k.id()]
	s.mu.Unlock()
	if !ok || time.Since(snap.at) > 10*time.Minute {
		return api.QuotaFetchResponse{}, errors.New("额度未同步或已过期，请运行本地同步助手；模型调用不受影响")
	}
	return api.QuotaFetchResponse{Subscription: &api.QuotaSubscription{Plan: "Token Plan · 同步于 " + snap.at.UTC().Format("15:04:05 UTC")}, Groups: snap.groups}, nil
}
