package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func isImageExecutorRequest(r api.ExecutorRequest) bool {
	return strings.EqualFold(strings.TrimSpace(r.Format), "openai-image") || strings.EqualFold(strings.TrimSpace(r.SourceFormat), "openai-image")
}

func imageEndpointFromRequest(r api.ExecutorRequest) (string, bool) {
	if r.Metadata != nil {
		if p, ok := r.Metadata["request_path"].(string); ok {
			if strings.HasSuffix(strings.TrimSpace(p), "/images/edits") {
				return gateway + "/images/edits", true
			}
		}
	}
	return gateway + "/images/generations", false
}

func (s *service) execute(c client, r api.ExecutorRequest, streamID string, stream bool) (any, error) {
	k, err := parse(r.StorageJSON)
	if err != nil {
		return nil, err
	}
	if k.Disabled {
		return nil, errors.New("SenseNova 凭据已禁用")
	}
	if isImageExecutorRequest(r) {
		return s.executeImage(c, k, r)
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(r.Payload, &body) != nil || body == nil || r.Model == "" {
		return nil, abi.NewError("invalid_request", "invalid chat request", 400)
	}
	body["model"], _ = json.Marshal(r.Model)
	body["stream"], _ = json.Marshal(stream)
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req := c.request(gateway+"/chat/completions", k.Key, payload)
	if !stream {
		var res api.HTTPResponse
		if err = c.call(abi.MethodHostHTTPDo, req, &res); err != nil {
			return nil, err
		}
		if err = s.httpError(k, r.Model, res.StatusCode, res.Headers); err != nil {
			return nil, err
		}
		if !json.Valid(res.Body) {
			return nil, abi.NewError("invalid_output", "invalid SenseNova JSON", 502)
		}
		return api.ExecutorResponse{Payload: res.Body, Headers: http.Header{"Content-Type": {"application/json"}}}, nil
	}
	if streamID == "" {
		return nil, errors.New("missing CPA stream ID")
	}
	req["headers"].(http.Header).Set("Accept", "text/event-stream")
	var res struct {
		Status  int    `json:"status_code"`
		Stream  string `json:"stream_id"`
		Headers http.Header
	}
	if err = c.call(abi.MethodHostHTTPDoStream, req, &res); err != nil {
		return nil, err
	}
	if err = s.httpError(k, r.Model, res.Status, res.Headers); err != nil {
		if res.Stream != "" {
			_ = c.call(abi.MethodHostHTTPStreamClose, object{"stream_id": res.Stream}, nil)
		}
		return nil, err
	}
	if res.Stream == "" {
		return nil, errors.New("missing HTTP stream ID")
	}
	go c.pipe(res.Stream, streamID)
	return object{"headers": http.Header{"Content-Type": {"text/event-stream"}, "Cache-Control": {"no-cache"}}}, nil
}

func (s *service) httpError(k credential, model string, code int, headers http.Header) error {
	if code == http.StatusTooManyRequests {
		return s.rateLimitError(k, model, headers)
	}
	return status(code, headers)
}

func (s *service) rateLimitError(k credential, model string, headers http.Header) error {
	e := abi.NewError("sensenova_http", "SenseNova HTTP 429", http.StatusTooManyRequests)
	e.Retryable = true
	if n, err := strconv.Atoi(headers.Get("Retry-After")); err == nil && n > 0 {
		e.RetryAfterSeconds = n
	}
	if k.Console != nil && k.Console.Access != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pools, err := s.console.readPools(ctx, k.Console)
		cancel()
		if err == nil {
			if seconds := cooldownSecondsForModel(pools, model, time.Now()); seconds > e.RetryAfterSeconds {
				e.RetryAfterSeconds = seconds
			}
		}
	}
	return e
}

func (s *service) executeImage(c client, k credential, r api.ExecutorRequest) (any, error) {
	if r.Stream {
		return nil, abi.NewError("invalid_request", "商汤图片接口暂不支持流式输出", 400)
	}
	endpoint, edits := imageEndpointFromRequest(r)
	payload := r.Payload
	if len(payload) == 0 {
		payload = r.OriginalRequest
	}
	var err error
	if edits {
		payload, err = normalizeImageEditsPayload(r, payload)
	} else {
		payload, err = normalizeImageGenerationPayload(r, payload)
	}
	if err != nil {
		return nil, abi.NewError("invalid_request", err.Error(), 400)
	}
	req := c.request(endpoint, k.Key, payload)
	var res api.HTTPResponse
	if err = c.call(abi.MethodHostHTTPDo, req, &res); err != nil {
		return nil, err
	}
	if err = s.httpError(k, r.Model, res.StatusCode, res.Headers); err != nil {
		return nil, err
	}
	if !json.Valid(res.Body) {
		return nil, abi.NewError("invalid_output", "invalid SenseNova image JSON", 502)
	}
	return api.ExecutorResponse{Payload: res.Body, Headers: http.Header{"Content-Type": {"application/json"}}}, nil
}

func normalizeImageGenerationPayload(r api.ExecutorRequest, payload []byte) ([]byte, error) {
	var doc map[string]json.RawMessage
	if json.Unmarshal(payload, &doc) != nil || doc == nil {
		return nil, errors.New("无效的图片生成请求")
	}
	if r.Model != "" {
		doc["model"], _ = json.Marshal(r.Model)
	}
	return json.Marshal(doc)
}

func isMultipartPayload(r api.ExecutorRequest, payload []byte) bool {
	ctype := ""
	if r.Headers != nil {
		ctype = strings.ToLower(r.Headers.Get("Content-Type"))
	}
	if strings.HasPrefix(ctype, "multipart/") {
		return true
	}
	trimmed := bytes.TrimSpace(payload)
	return len(trimmed) > 0 && bytes.HasPrefix(trimmed, []byte("--")) && bytes.Contains(trimmed[:min(len(trimmed), 512)], []byte("Content-Disposition"))
}

func normalizeImageEditsPayload(r api.ExecutorRequest, payload []byte) ([]byte, error) {
	if isMultipartPayload(r, payload) {
		return multipartImageEditsPayload(r, payload)
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(payload, &doc) != nil || doc == nil {
		return nil, errors.New("无效的图片编辑请求")
	}
	if r.Model != "" {
		doc["model"], _ = json.Marshal(r.Model)
	}
	if _, ok := doc["images"]; !ok {
		if raw, ok := doc["image"]; ok {
			var dataURL string
			if json.Unmarshal(raw, &dataURL) == nil {
				doc["images"], _ = json.Marshal([]map[string]string{{"image_url": dataURL}})
			} else {
				var list []string
				if json.Unmarshal(raw, &list) == nil {
					images := make([]map[string]string, 0, len(list))
					for _, item := range list {
						images = append(images, map[string]string{"image_url": item})
					}
					doc["images"], _ = json.Marshal(images)
				}
			}
		}
	}
	if _, ok := doc["images"]; !ok {
		return nil, errors.New("图片编辑请求缺少 images[].image_url")
	}
	return json.Marshal(doc)
}

func multipartImageEditsPayload(r api.ExecutorRequest, payload []byte) ([]byte, error) {
	ctype := ""
	if r.Headers != nil {
		ctype = r.Headers.Get("Content-Type")
	}
	_, params, _ := mime.ParseMediaType(ctype)
	boundary := strings.TrimSpace(params["boundary"])
	if boundary == "" {
		first := payload
		if i := bytes.IndexByte(first, '\n'); i >= 0 {
			first = first[:i]
		}
		boundary = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(first)), "--"))
	}
	if boundary == "" {
		return nil, errors.New("图片编辑请求缺少 multipart boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(payload), boundary)
	fields := map[string]any{}
	images := make([]map[string]string, 0, 2)
	for {
		part, errPart := reader.NextPart()
		if errors.Is(errPart, io.EOF) {
			break
		}
		if errPart != nil {
			return nil, errors.New("无效的图片编辑 multipart 请求")
		}
		name := part.FormName()
		data, errRead := io.ReadAll(io.LimitReader(part, 32<<20))
		_ = part.Close()
		if errRead != nil {
			return nil, errors.New("读取图片编辑附件失败")
		}
		if name == "image" || name == "image[]" || name == "images" {
			mimeType := strings.TrimSpace(part.Header.Get("Content-Type"))
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
			images = append(images, map[string]string{"image_url": "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)})
			continue
		}
		value := strings.TrimSpace(string(data))
		switch name {
		case "prompt", "size", "response_format", "output_format":
			if value != "" {
				fields[name] = value
			}
		case "n":
			if n, errAtoi := strconv.Atoi(value); errAtoi == nil {
				fields[name] = n
			}
		case "watermark", "prompt_extend", "self_correction":
			if b, errParse := strconv.ParseBool(value); errParse == nil {
				fields[name] = b
			}
		}
	}
	if len(images) == 0 {
		return nil, errors.New("图片编辑请求缺少参考图片")
	}
	fields["images"] = images
	if r.Model != "" {
		fields["model"] = r.Model
	}
	return json.Marshal(fields)
}

// CPA delivers arbitrary HTTP chunks, but the chat translator consumes SSE lines.
func (c client) pipe(src, dst string) {
	read := object{"stream_id": src}
	closeMsg := object{"stream_id": dst, "error": "SenseNova stream interrupted"}
	defer c.call(abi.MethodHostStreamClose, closeMsg, nil)
	defer c.call(abi.MethodHostHTTPStreamClose, read, nil)
	var buf []byte
	for {
		var chunk struct {
			Payload []byte
			Done    bool
			Error   string
		}
		if c.call(abi.MethodHostHTTPStreamRead, read, &chunk) != nil || chunk.Error != "" {
			return
		}
		buf = append(buf, chunk.Payload...)
		for len(buf) > 0 {
			i := bytes.IndexByte(buf, '\n') + 1
			if i == 0 {
				if !chunk.Done {
					break
				}
				i = len(buf)
			}
			line := bytes.TrimSpace(buf[:i])
			buf = buf[i:]
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			if c.call(abi.MethodHostStreamEmit, object{"stream_id": dst, "payload": append(bytes.Clone(line), '\n', '\n')}, nil) != nil {
				return
			}
			if bytes.Equal(bytes.TrimSpace(line[5:]), []byte("[DONE]")) {
				delete(closeMsg, "error")
				return
			}
		}
		if len(buf) > 16<<20 || chunk.Done {
			return
		}
	}
}
