package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Compare subject hints only to reject mismatches, never as proof of authorization.
func accountSubject(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[1])
	var info struct {
		Sub string `json:"sub"`
	}
	if e != nil || json.Unmarshal(b, &info) != nil {
		return ""
	}
	return info.Sub
}
