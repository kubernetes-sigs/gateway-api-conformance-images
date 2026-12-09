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

package main

import (
	"flag"
	"os"

	"github.com/spf13/pflag"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/datastore"
	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/server"
)

func main() {
	zapOpts := zap.Options{Development: true}
	zapOpts.BindFlags(flag.CommandLine)
	pflag.CommandLine.AddGoFlagSet(flag.CommandLine)

	opts := server.NewOptions()
	opts.AddFlags(pflag.CommandLine)
	pflag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&zapOpts)))
	setupLog := ctrl.Log.WithName("setup")

	if err := opts.Validate(); err != nil {
		setupLog.Error(err, "Invalid flags")
		os.Exit(1)
	}

	ctx := ctrl.SetupSignalHandler()

	cfg, err := ctrl.GetConfig()
	if err != nil {
		setupLog.Error(err, "Failed to get Kubernetes rest config")
		os.Exit(1)
	}

	ds := datastore.NewDatastore(datastore.EndpointPool{
		Selector:    opts.PodSelector,
		TargetPorts: opts.TargetPorts,
	})

	mgr, err := server.NewDefaultManager(opts.PodNamespace, cfg)
	if err != nil {
		setupLog.Error(err, "Failed to create controller manager")
		os.Exit(1)
	}

	runner := &server.ExtProcServerRunner{
		GrpcPort:       opts.GRPCPort,
		GrpcHealthPort: opts.GRPCHealthPort,
		Datastore:      ds,
	}

	if err := runner.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to setup EPP controllers")
		os.Exit(1)
	}

	if err := mgr.Add(runner.AsRunnable()); err != nil {
		setupLog.Error(err, "Failed to add runner to manager")
		os.Exit(1)
	}

	// Start health server directly so it is available immediately, before cache sync.
	go func() {
		if err := runner.HealthServerRunnable(setupLog).Start(ctx); err != nil {
			setupLog.Error(err, "Health server exited")
		}
	}()

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctx); err != nil {
		setupLog.Error(err, "Problem running manager")
		os.Exit(1)
	}
}
