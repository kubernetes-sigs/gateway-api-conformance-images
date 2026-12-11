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
// ext_authz protocol, and allows a request only when one of its request
// headers matches one of the configured rules.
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

// rule allows a request whose header has one of values.
type rule struct {
	header string // lower case
	values []string
}

// parseRules parses "name=v1,v2;name2=v3". A request is allowed when any
// rule matches (OR across rules and values).
func parseRules(s string) ([]rule, error) {
	var rules []rule
	for part := range strings.SplitSeq(s, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, vals, ok := strings.Cut(part, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		if !ok || name == "" || strings.TrimSpace(vals) == "" {
			return nil, fmt.Errorf("invalid rule %q, want name=value[,value]", part)
		}
		r := rule{header: name}
		for v := range strings.SplitSeq(vals, ",") {
			r.values = append(r.values, strings.TrimSpace(v))
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// allowed reports whether a header returned by get matches any rule.
func allowed(rules []rule, get func(name string) string) bool {
	for _, r := range rules {
		if slices.Contains(r.values, get(r.header)) {
			return true
		}
	}
	return false
}

type grpcServer struct {
	authv3.UnimplementedAuthorizationServer
	rules []rule
}

func (s *grpcServer) Check(_ context.Context, req *authv3.CheckRequest) (*authv3.CheckResponse, error) {
	// Envoy sends header names in lower case.
	headers := req.GetAttributes().GetRequest().GetHttp().GetHeaders()
	if !allowed(s.rules, func(name string) string { return headers[name] }) {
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
		if !allowed(rules, r.Header.Get) {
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
