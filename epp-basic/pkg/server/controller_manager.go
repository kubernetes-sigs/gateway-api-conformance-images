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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

// defaultManagerOptions returns the default options used to create the manager.
func defaultManagerOptions(podNamespace string) ctrl.Options {
	return ctrl.Options{
		Cache: cache.Options{
			ByObject: map[client.Object]cache.ByObject{
				&corev1.Pod{}: {
					Namespaces: map[string]cache.Config{
						podNamespace: {},
					},
				},
			},
		},
		// Nothing scrapes epp-basic, so the metrics endpoint stays off.
		Metrics: metricsserver.Options{BindAddress: "0"},
	}
}

// NewDefaultManager creates a new controller manager that watches pods in the given namespace.
func NewDefaultManager(podNamespace string, restConfig *rest.Config) (ctrl.Manager, error) {
	manager, err := ctrl.NewManager(restConfig, defaultManagerOptions(podNamespace))
	if err != nil {
		return nil, fmt.Errorf("failed to create controller manager: %v", err)
	}
	return manager, nil
}
