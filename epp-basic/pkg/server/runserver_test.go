/*
Copyright 2025 The Kubernetes Authors.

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

package server_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/pflag"

	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/server"
)

func TestNewOptionsDefaults(t *testing.T) {
	opts := server.NewOptions()

	if opts.GRPCPort != server.DefaultGrpcPort {
		t.Errorf("GRPCPort = %d, want %d", opts.GRPCPort, server.DefaultGrpcPort)
	}
	if opts.GRPCHealthPort != server.DefaultGrpcHealthPort {
		t.Errorf("GRPCHealthPort = %d, want %d", opts.GRPCHealthPort, server.DefaultGrpcHealthPort)
	}
}

func TestPodFlags(t *testing.T) {
	opts := server.NewOptions()
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	opts.AddFlags(fs)

	if err := opts.Validate(); err == nil {
		t.Error("Validate() = nil without the pod flags, want an error")
	}

	args := []string{"--pod-namespace", "ns", "--pod-selector", "app=model-server,tier=test", "--target-ports", "3000,3002"}
	if err := fs.Parse(args); err != nil {
		t.Fatalf("Parse(%v) error: %v", args, err)
	}
	if err := opts.Validate(); err != nil {
		t.Errorf("Validate() error: %v", err)
	}
	if opts.PodNamespace != "ns" {
		t.Errorf("PodNamespace = %q, want %q", opts.PodNamespace, "ns")
	}
	if diff := cmp.Diff(map[string]string{"app": "model-server", "tier": "test"}, opts.PodSelector); diff != "" {
		t.Errorf("PodSelector mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]int{3000, 3002}, opts.TargetPorts); diff != "" {
		t.Errorf("TargetPorts mismatch (-want +got):\n%s", diff)
	}
}
