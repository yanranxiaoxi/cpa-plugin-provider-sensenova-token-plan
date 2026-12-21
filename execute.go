package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func (c client) execute(r api.ExecutorRequest, streamID string, stream bool) (any, error) {
	k, err := parse(r.StorageJSON)
	if err != nil {
		return nil, err
	}
	if k.Disabled {
		return nil, errors.New("SenseNova 凭据已禁用")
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
		if err = status(res.StatusCode, res.Headers); err != nil {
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
	if err = status(res.Status, res.Headers); err != nil {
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
