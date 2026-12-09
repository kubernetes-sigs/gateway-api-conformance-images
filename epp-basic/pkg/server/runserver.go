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
	"context"
	"crypto/tls"
	"fmt"
	"sync/atomic"
	"time"

	extProcPb "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/go-logr/logr"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthgrpc "google.golang.org/grpc/health/grpc_health_v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/internal/runnable"
	tlsutil "sigs.k8s.io/gateway-api-conformance-images/epp-basic/internal/tls"
	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/controller"
	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/datastore"
	"sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/handlers"
)

// ExtProcServerRunner provides methods to manage an external process server.
type ExtProcServerRunner struct {
	GrpcPort       int
	GrpcHealthPort int
	Datastore      datastore.Datastore

	pods *controller.PodReconciler
	// ready is set once the existing pods are loaded and the ext-proc server is about to listen.
	ready atomic.Bool
}

// SetupWithManager sets up the runner with the given manager.
func (r *ExtProcServerRunner) SetupWithManager(mgr ctrl.Manager) error {
	r.pods = &controller.PodReconciler{
		Datastore: r.Datastore,
		Reader:    mgr.GetClient(),
	}
	if err := r.pods.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("failed setting up PodReconciler - %w", err)
	}
	return nil
}

// AsRunnable returns a Runnable that can be used to start the ext-proc gRPC server.
// SetupWithManager must be called first.
func (r *ExtProcServerRunner) AsRunnable() manager.Runnable {
	return manager.RunnableFunc(func(ctx context.Context) error {
		cert, err := tlsutil.CreateSelfSignedTLSCertificate()
		if err != nil {
			return fmt.Errorf("failed to create self-signed certificate: %w", err)
		}
		creds := credentials.NewTLS(&tls.Config{
			Certificates: []tls.Certificate{cert},
			NextProtos:   []string{"h2"},
		})
		srv := grpc.NewServer(grpc.Creds(creds))

		extProcServer := handlers.NewStreamingServer(r.Datastore)
		extProcPb.RegisterExternalProcessorServer(srv, extProcServer)

		// Load the pods that already exist, so that the health server only reports
		// SERVING once endpoints can be picked. The listener opens right after.
		if err := r.pods.SyncPods(ctx); err != nil {
			return fmt.Errorf("failed to load pods: %w", err)
		}
		r.ready.Store(true)

		// Forward to the gRPC runnable.
		return runnable.GRPCServer("ext-proc", srv, r.GrpcPort).Start(ctx)
	})
}

// HealthServerRunnable returns a Runnable that starts a dedicated gRPC health server
// on GrpcHealthPort for liveness and readiness probes.
func (r *ExtProcServerRunner) HealthServerRunnable(logger logr.Logger) manager.Runnable {
	return manager.RunnableFunc(func(ctx context.Context) error {
		srv := grpc.NewServer()
		healthcheck := health.NewServer()
		healthgrpc.RegisterHealthServer(srv, healthcheck)
		healthcheck.SetServingStatus("inference-extension", healthgrpc.HealthCheckResponse_NOT_SERVING)
		logger.Info("Starting gRPC health server", "port", r.GrpcHealthPort)

		// Flip to SERVING once the ext-proc runnable has loaded the pods.
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(100 * time.Millisecond):
					if r.ready.Load() {
						healthcheck.SetServingStatus("inference-extension", healthgrpc.HealthCheckResponse_SERVING)
						return
					}
				}
			}
		}()

		return runnable.GRPCServer("health", srv, r.GrpcHealthPort).Start(ctx)
	})
}
