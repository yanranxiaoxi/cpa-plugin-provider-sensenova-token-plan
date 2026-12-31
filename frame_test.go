package main

import (
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"net/http"
	"strings"
	"testing"
)

func TestRelinkInSameOriginPanel(t *testing.T) {
	s := newService(nil)
	defer s.Close()
	r := s.relink(client{}, api.ManagementRequest{Method: http.MethodGet, Path: "/relink"})
	policy := r.Headers.Get("Content-Security-Policy")
	if r.StatusCode != 200 || !strings.Contains(policy, "frame-ancestors 'self';") || !strings.Contains(policy, "connect-src 'self';") || r.Headers.Get("Cache-Control") != "no-store" {
		t.Fatal(policy)
	}
	v, err := s.manage(client{}, api.ManagementRequest{Method: http.MethodGet, Path: "/connect"})
	if err != nil {
		t.Fatal(err)
	}
	setup := v.(api.ManagementResponse)
	if !strings.Contains(setup.Headers.Get("Content-Security-Policy"), "frame-ancestors 'none';") || !strings.Contains(string(setup.Body), `href="./relink"`) {
		t.Fatal("setup must stay standalone with a relink shortcut")
	}
}
