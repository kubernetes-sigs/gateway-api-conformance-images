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
	"reflect"
	"slices"
	"strings"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/genproto/googleapis/rpc/code"
)

// Mirrors the KAN ExternalAuth tests: allow initialize, and tools/call only
// for get-sum and get-env.
const testRules = "Mcp-Method=initialize; Mcp-Method=tools/call & Mcp-Name=get-sum,get-env"

// Headers are name/value pairs so a header can repeat.
var cases = []struct {
	name    string
	headers [][2]string
	allow   bool
}{
	{"initialize", [][2]string{{"Mcp-Method", "initialize"}}, true},
	{"allowed tool", [][2]string{{"Mcp-Method", "tools/call"}, {"Mcp-Name", "get-env"}}, true},
	{"other tool", [][2]string{{"Mcp-Method", "tools/call"}, {"Mcp-Name", "delete-all"}}, false},
	{"allowed tool, other method", [][2]string{{"Mcp-Method", "prompts/get"}, {"Mcp-Name", "get-sum"}}, false},
	{"allowed tool, no method", [][2]string{{"Mcp-Name", "get-sum"}}, false},
	{"repeated header with a value not allowed", [][2]string{{"Mcp-Method", "tools/call"}, {"Mcp-Name", "get-sum"}, {"Mcp-Name", "delete-all"}}, false},
	{"no headers", nil, false},
}

// A check runs one authorization request and returns whether it was allowed
// and the x-ext-authz-check value in the response.
type check func(t *testing.T, rules []rule, headers [][2]string) (bool, string)

var checks = map[string]check{
	"grpc headers":    grpcCheck(false),
	"grpc header_map": grpcCheck(true),
	"http":            httpCheck,
}

func grpcCheck(rawHeaders bool) check {
	return func(t *testing.T, rules []rule, headers [][2]string) (bool, string) {
		h := &authv3.AttributeContext_HttpRequest{}
		if rawHeaders {
			// encode_raw_headers: lower case names, one entry per value.
			h.HeaderMap = &corev3.HeaderMap{}
			for _, kv := range headers {
				h.HeaderMap.Headers = append(h.HeaderMap.Headers, &corev3.HeaderValue{Key: strings.ToLower(kv[0]), RawValue: []byte(kv[1])})
			}
		} else {
			// Envoy joins repeated headers with a comma. Names keep their case
			// to check that lookups don't depend on it.
			m := map[string]string{}
			for _, kv := range headers {
				if v, ok := m[kv[0]]; ok {
					m[kv[0]] = v + "," + kv[1]
				} else {
					m[kv[0]] = kv[1]
				}
			}
			h.Headers = m
		}
		req := &authv3.CheckRequest{Attributes: &authv3.AttributeContext{Request: &authv3.AttributeContext_Request{Http: h}}}
		resp, err := (&grpcServer{rules: rules}).Check(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		allowed := resp.GetStatus().GetCode() == int32(code.Code_OK)
		if !allowed && resp.GetDeniedResponse().GetStatus().GetCode() != typev3.StatusCode_Forbidden {
			t.Errorf("denied status = %v, want 403", resp.GetDeniedResponse().GetStatus())
		}
		var result string
		// Read the denied response too, so a 403 that carries the header fails.
		for _, o := range slices.Concat(resp.GetOkResponse().GetHeaders(), resp.GetDeniedResponse().GetHeaders()) {
			if o.GetHeader().GetKey() == resultHeader {
				result = o.GetHeader().GetValue()
			}
		}
		return allowed, result
	}
}

func httpCheck(t *testing.T, rules []rule, headers [][2]string) (bool, string) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp", nil)
	for _, kv := range headers {
		req.Header.Add(kv[0], kv[1])
	}
	rec := httptest.NewRecorder()
	httpHandler(rules).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 200 or 403", rec.Code)
	}
	return rec.Code == http.StatusOK, rec.Header().Get(resultHeader)
}

func TestCheck(t *testing.T) {
	rules, err := parseRules(testRules)
	if err != nil {
		t.Fatal(err)
	}
	for name, check := range checks {
		for _, tc := range cases {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				allowed, result := check(t, rules, tc.headers)
				if allowed != tc.allow {
					t.Fatalf("allowed = %v, want %v", allowed, tc.allow)
				}
				want := ""
				if tc.allow {
					want = resultValue
				}
				if result != want {
					t.Errorf("%s = %q, want %q", resultHeader, result, want)
				}
			})
		}
	}
}

func TestNoRulesDenies(t *testing.T) {
	for name, check := range checks {
		allowed, result := check(t, nil, [][2]string{{"Mcp-Method", "initialize"}})
		if allowed || result != "" {
			t.Errorf("%s: allowed = %v, %s = %q; want denied without it", name, allowed, resultHeader, result)
		}
	}
}

func TestParseRules(t *testing.T) {
	for _, bad := range []string{"novalue", "=x", "name=", "name=a,", "name=,", "name=a,,b", "a=b&", "&a=b", "a=b&c"} {
		if _, err := parseRules(bad); err == nil {
			t.Errorf("parseRules(%q) succeeded, want error", bad)
		}
	}
	for _, empty := range []string{"", " ; "} {
		if rules, err := parseRules(empty); err != nil || len(rules) != 0 {
			t.Errorf("parseRules(%q) = %v, %v; want no rules", empty, rules, err)
		}
	}
	got, err := parseRules("a=b; c=d & e=f, g")
	want := []rule{
		{{header: "a", values: []string{"b"}}},
		{{header: "c", values: []string{"d"}}, {header: "e", values: []string{"f", "g"}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseRules = %+v, %v; want %+v", got, err, want)
	}
}
