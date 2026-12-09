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
	"github.com/spf13/pflag"
)

const (
	DefaultGrpcPort       = 9002
	DefaultGrpcHealthPort = 9003
)

// Options contains configuration values necessary to create and run epp-basic.
type Options struct {
	GRPCPort       int    // gRPC port used for communicating with Envoy proxy.
	GRPCHealthPort int    // Port for gRPC liveness and readiness probes.
	PoolNamespace  string // Namespace of the InferencePool this Endpoint Picker is associated with.
	PoolName       string // Name of the InferencePool this Endpoint Picker is associated with.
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
	fs.StringVar(&opts.PoolNamespace, "pool-namespace", opts.PoolNamespace,
		"Namespace of the InferencePool this Endpoint Picker is associated with.")
	fs.StringVar(&opts.PoolName, "pool-name", opts.PoolName, "Name of the InferencePool this Endpoint Picker is associated with.")
	fs.IntVar(&opts.GRPCHealthPort, "grpc-health-port", opts.GRPCHealthPort, "Port for gRPC liveness and readiness probes.")
}
