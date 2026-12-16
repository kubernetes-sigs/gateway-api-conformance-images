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

// ext-authz-basic is a stateless external authorization server for
// conformance tests. It serves the Envoy ext_authz gRPC API and the HTTP
// ext_authz protocol, and allows a request only when its headers match one
// of the configured rules.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/genproto/googleapis/rpc/code"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
)

const (
	// resultHeader is added to allowed requests so tests can check that the
	// gateway forwards headers set by the authorization server.
	resultHeader = "x-ext-authz-check"
	resultValue  = "allowed"
)

// term matches a request that has the header, with every value of it one of
// values.
type term struct {
	header string
	values []string
}

// rule matches a request when all of its terms match.
type rule []term

// parseRules parses rules separated by ";". A rule is one or more terms
// joined by "&", and a term is "name=value[,value]". A request is allowed
// when any rule matches.
func parseRules(s string) ([]rule, error) {
	var rules []rule
	for part := range strings.SplitSeq(s, ";") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		var r rule
		for t := range strings.SplitSeq(part, "&") {
			name, vals, ok := strings.Cut(t, "=")
			name = strings.TrimSpace(name)
			if !ok || name == "" {
				return nil, fmt.Errorf("invalid term %q, want name=value[,value]", t)
			}
			tm := term{header: name}
			for v := range strings.SplitSeq(vals, ",") {
				v = strings.TrimSpace(v)
				// A trailing or doubled comma is a typo, not a value to allow.
				if v == "" {
					return nil, fmt.Errorf("empty value in term %q", t)
				}
				tm.values = append(tm.values, v)
			}
			r = append(r, tm)
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// allowed reports whether any rule matches. get returns every value of a
// header, matching its name case-insensitively, and nothing when the request
// does not have it.
func allowed(rules []rule, get func(name string) []string) bool {
	for _, r := range rules {
		if r.matches(get) {
			return true
		}
	}
	return false
}

func (r rule) matches(get func(name string) []string) bool {
	for _, t := range r {
		got := get(t.header)
		if len(got) == 0 {
			return false
		}
		for _, v := range got {
			if !slices.Contains(t.values, v) {
				return false
			}
		}
	}
	return true
}

// grpcHeaders looks up the request headers of a CheckRequest. Envoy sends
// them in the headers map, or in header_map when encode_raw_headers is set.
func grpcHeaders(req *authv3.AttributeContext_HttpRequest) func(name string) []string {
	return func(name string) []string {
		var vals []string
		for k, v := range req.GetHeaders() {
			if strings.EqualFold(k, name) {
				vals = append(vals, v)
			}
		}
		for _, h := range req.GetHeaderMap().GetHeaders() {
			if !strings.EqualFold(h.GetKey(), name) {
				continue
			}
			if raw := h.GetRawValue(); len(raw) > 0 {
				vals = append(vals, string(raw))
			} else {
				vals = append(vals, h.GetValue())
			}
		}
		return vals
	}
}

type grpcServer struct {
	authv3.UnimplementedAuthorizationServer
	rules []rule
}

func (s *grpcServer) Check(_ context.Context, req *authv3.CheckRequest) (*authv3.CheckResponse, error) {
	if !allowed(s.rules, grpcHeaders(req.GetAttributes().GetRequest().GetHttp())) {
		return &authv3.CheckResponse{
			Status: &status.Status{Code: int32(code.Code_PERMISSION_DENIED)},
			HttpResponse: &authv3.CheckResponse_DeniedResponse{DeniedResponse: &authv3.DeniedHttpResponse{
				Status: &typev3.HttpStatus{Code: typev3.StatusCode_Forbidden},
			}},
		}, nil
	}
	return &authv3.CheckResponse{
		Status: &status.Status{Code: int32(code.Code_OK)},
		HttpResponse: &authv3.CheckResponse_OkResponse{OkResponse: &authv3.OkHttpResponse{
			Headers: []*corev3.HeaderValueOption{{Header: &corev3.HeaderValue{Key: resultHeader, Value: resultValue}}},
		}},
	}, nil
}

// httpHandler implements the HTTP ext_authz protocol: a 2xx response allows
// the request, anything else denies it.
func httpHandler(rules []rule) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed(rules, r.Header.Values) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set(resultHeader, resultValue)
		w.WriteHeader(http.StatusOK)
	})
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	rules, err := parseRules(os.Getenv("ALLOW_RULES"))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("allow rules: %+v", rules)

	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", ":"+getenv("GRPC_PORT", "9001"))
	if err != nil {
		log.Fatal(err)
	}
	gs := grpc.NewServer()
	authv3.RegisterAuthorizationServer(gs, &grpcServer{rules: rules})
	go func() { log.Fatal(gs.Serve(lis)) }()

	hs := &http.Server{
		Addr:              ":" + getenv("HTTP_PORT", "9002"),
		Handler:           httpHandler(rules),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(hs.ListenAndServe())
}
