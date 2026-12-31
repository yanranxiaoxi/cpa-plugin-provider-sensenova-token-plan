package main

import (
	abi "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	api "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"strings"
	"testing"
)

func TestPrivateReconnectEntry(t *testing.T) {
	s := newService(nil)
	defer s.Close()
	r, err := s.dispatch(abi.MethodManagementRegister, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, resource := range r.(object)["resources"].([]api.ResourceRoute) {
		if resource.Menu != "" {
			t.Fatal("unexpected sidebar menu")
		}
		paths[resource.Path] = true
	}
	if !paths["connect"] || !paths["relink"] || !strings.Contains(string(page), `href="./relink"`) {
		t.Fatal("missing reconnect path")
	}
	for _, raw := range [][]byte{page, relinkPage} {
		html := string(raw)
		_, after, ok := strings.Cut(html, `id="savePassword"`)
		attrs, _, _ := strings.Cut(after, ">")
		if !ok || strings.Contains(attrs, "checked") || !strings.Contains(html, "明文写入") || !strings.Contains(html, "save_"+"password:") {
			t.Fatal("missing explicit consent")
		}
		if provider == "modelbest" && !strings.Contains(html, "二次验证") {
			t.Fatal("missing second-factor warning")
		}
	}
}
