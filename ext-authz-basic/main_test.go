/*
Copyright The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	"google.golang.org/genproto/googleapis/rpc/code"
)

// Mirrors the KAN ExternalAuth tests: allow initialize, and tools/call only
// for get-sum and get-env.
const testRules = "Mcp-Method=initialize; Mcp-Name=get-sum,get-env"

var cases = []struct {
	name    string
	headers map[string]string
	allow   bool
}{
	{"initialize", map[string]string{"Mcp-Method": "initialize"}, true},
	{"allowed tool", map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "get-env"}, true},
	{"other tool", map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "delete-all"}, false},
	{"no headers", nil, false},
}

func TestParseRules(t *testing.T) {
	for _, bad := range []string{"novalue", "=x", "name="} {
		if _, err := parseRules(bad); err == nil {
			t.Errorf("parseRules(%q) succeeded, want error", bad)
		}
	}
	rules, err := parseRules("")
	if err != nil || len(rules) != 0 {
		t.Fatalf("parseRules(\"\") = %v, %v; want no rules", rules, err)
	}
}

func TestGRPCCheck(t *testing.T) {
	rules, err := parseRules(testRules)
	if err != nil {
		t.Fatal(err)
	}
	s := &grpcServer{rules: rules}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lower := map[string]string{} // Envoy sends header names in lower case
			for k, v := range tc.headers {
				lower[strings.ToLower(k)] = v
			}
			req := &authv3.CheckRequest{Attributes: &authv3.AttributeContext{
				Request: &authv3.AttributeContext_Request{Http: &authv3.AttributeContext_HttpRequest{Headers: lower}},
			}}
			resp, err := s.Check(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if got := resp.GetStatus().GetCode() == int32(code.Code_OK); got != tc.allow {
				t.Fatalf("allowed = %v, want %v", got, tc.allow)
			}
			if tc.allow {
				hs := resp.GetOkResponse().GetHeaders()
				if len(hs) != 1 || hs[0].GetHeader().GetKey() != resultHeader {
					t.Errorf("ok response headers = %v, want %s", hs, resultHeader)
				}
			} else if resp.GetDeniedResponse().GetStatus().GetCode() != 403 {
				t.Errorf("denied status = %v, want 403", resp.GetDeniedResponse().GetStatus())
			}
		})
	}
}

func TestHTTPCheck(t *testing.T) {
	rules, err := parseRules(testRules)
	if err != nil {
		t.Fatal(err)
	}
	h := httpHandler(rules)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			want := http.StatusForbidden
			if tc.allow {
				want = http.StatusOK
			}
			if rec.Code != want {
				t.Fatalf("status = %d, want %d", rec.Code, want)
			}
			if tc.allow && rec.Header().Get(resultHeader) != resultValue {
				t.Errorf("missing %s header", resultHeader)
			}
		})
	}
}
