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

package server

import (
	"errors"

	"github.com/spf13/pflag"
)

const (
	DefaultGrpcPort       = 9002
	DefaultGrpcHealthPort = 9003
)

// Options contains configuration values necessary to create and run epp-basic.
type Options struct {
	GRPCPort       int               // gRPC port used for communicating with Envoy proxy.
	GRPCHealthPort int               // Port for gRPC liveness and readiness probes.
	PodNamespace   string            // Namespace of the model server pods to pick endpoints from.
	PodSelector    map[string]string // Labels that select the model server pods.
	TargetPorts    []int             // Ports the model server pods serve on.
}

// NewOptions returns a new Options struct initialized with the default values.
func NewOptions() *Options {
	return &Options{
		GRPCPort:       DefaultGrpcPort,
		GRPCHealthPort: DefaultGrpcHealthPort,
	}
}

func (opts *Options) AddFlags(fs *pflag.FlagSet) {
	if fs == nil {
		fs = pflag.CommandLine
	}

	fs.IntVar(&opts.GRPCPort, "grpc-port", opts.GRPCPort, "gRPC port used for communicating with Envoy proxy.")
	fs.StringVar(&opts.PodNamespace, "pod-namespace", opts.PodNamespace, "Namespace of the model server pods to pick endpoints from.")
	fs.StringToStringVar(&opts.PodSelector, "pod-selector", opts.PodSelector,
		"Labels that select the model server pods, as comma-separated key=value pairs (e.g., 'app=model-server').")
	fs.IntSliceVar(&opts.TargetPorts, "target-ports", opts.TargetPorts,
		"Ports the model server pods serve on, as a comma-separated list (e.g., '3000,3002').")
	fs.IntVar(&opts.GRPCHealthPort, "grpc-health-port", opts.GRPCHealthPort, "Port for gRPC liveness and readiness probes.")
}

// Validate checks that the flags identifying the model server pods are set.
func (opts *Options) Validate() error {
	if opts.PodNamespace == "" || len(opts.PodSelector) == 0 || len(opts.TargetPorts) == 0 {
		return errors.New("--pod-namespace, --pod-selector and --target-ports are required")
	}
	return nil
}
