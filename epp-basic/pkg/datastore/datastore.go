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

package datastore

import (
	"context"
	"strconv"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
)

type Endpoint struct {
	NamespacedName types.NamespacedName
	PodName        string
	Address        string
	Port           string
}

// EndpointPool identifies the model server pods to pick from and the ports they serve on.
type EndpointPool struct {
	Selector    map[string]string
	TargetPorts []int
}

var AllPodsPredicate = func(_ *Endpoint) bool { return true }

// The datastore is a local cache of the pool's ready pods (currently all pulled from k8s-api)
type Datastore interface {
	// PoolLabelsMatch reports whether the given pod labels match the pool selector.
	PoolLabelsMatch(podLabels map[string]string) bool

	// PodList lists pods matching the given predicate.
	PodList(predicate func(*Endpoint) bool) []*Endpoint
	PodUpdateOrAddIfNotExist(ctx context.Context, pod *corev1.Pod) bool
	PodDelete(podName string)
}

// compile-time type assertion
var _ Datastore = &datastore{}

// NewDatastore creates a new data store for the given pool.
func NewDatastore(pool EndpointPool) Datastore {
	return &datastore{
		pool: pool,
		pods: &sync.Map{},
	}
}

type datastore struct {
	pool EndpointPool
	pods *sync.Map
}

func (ds *datastore) PoolLabelsMatch(podLabels map[string]string) bool {
	poolSelector := labels.SelectorFromSet(ds.pool.Selector)
	podSet := labels.Set(podLabels)
	return poolSelector.Matches(podSet)
}

// /// Pods/endpoints APIs ///
func (ds *datastore) PodList(predicate func(*Endpoint) bool) []*Endpoint {
	res := []*Endpoint{}

	ds.pods.Range(func(_, v any) bool {
		ep := v.(*Endpoint)
		if predicate(ep) {
			res = append(res, ep)
		}
		return true
	})

	return res
}

func (ds *datastore) PodUpdateOrAddIfNotExist(_ context.Context, pod *corev1.Pod) bool {
	pods := []*Endpoint{}
	for idx, port := range ds.pool.TargetPorts {
		pods = append(pods,
			&Endpoint{
				NamespacedName: createEndpointNamespacedName(pod, idx),
				PodName:        pod.Name,
				Address:        pod.Status.PodIP,
				Port:           strconv.Itoa(port),
			})
	}

	result := true
	for _, endpointMetadata := range pods {
		_, ok := ds.pods.Load(endpointMetadata.NamespacedName)
		if !ok {
			result = false
		}
		ds.pods.Store(endpointMetadata.NamespacedName, endpointMetadata)
	}

	return result
}

func (ds *datastore) PodDelete(podName string) {
	ds.pods.Range(func(k, v any) bool {
		ep := v.(*Endpoint)
		if ep.PodName == podName {
			ds.pods.Delete(k)
		}
		return true
	})
}

// createEndpointNamespacedName creates a namespaced name for an endpoint based on pod and rank index.
func createEndpointNamespacedName(pod *corev1.Pod, idx int) types.NamespacedName {
	return types.NamespacedName{
		Name:      pod.Name + "-rank-" + strconv.Itoa(idx),
		Namespace: pod.Namespace,
	}
}
