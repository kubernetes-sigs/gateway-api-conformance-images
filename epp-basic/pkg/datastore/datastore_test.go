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
	"maps"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	v1 "sigs.k8s.io/gateway-api-inference-extension/api/v1" // TODO(gateway-api#4919): Swap to sigs.k8s.io/gateway-api once InferencePool v1 migrates.

	testutil "sigs.k8s.io/gateway-api-conformance-images/epp-basic/pkg/util/testing"
)

func inferencePoolToEndpointPool(inferencePool *v1.InferencePool) *EndpointPool {
	if inferencePool == nil {
		return nil
	}
	targetPorts := make([]int, 0, len(inferencePool.Spec.TargetPorts))
	for _, p := range inferencePool.Spec.TargetPorts {
		targetPorts = append(targetPorts, int(p.Number))
	}
	selector := make(map[string]string, len(inferencePool.Spec.Selector.MatchLabels))
	for k, v := range inferencePool.Spec.Selector.MatchLabels {
		selector[string(k)] = string(v)
	}
	return &EndpointPool{
		Selector:    selector,
		TargetPorts: targetPorts,
		Namespace:   inferencePool.Namespace,
	}
}

func TestPoolGet_NoDeadlockWithConcurrentWrite(t *testing.T) {
	pool := &EndpointPool{
		Namespace:   "default",
		Selector:    map[string]string{"app": "vllm"},
		TargetPorts: []int{8000},
	}
	ds := &datastore{pool: pool}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			ds.mu.Lock()
			ds.pool = pool
			ds.mu.Unlock()
		}
	}()

	for range 1000 {
		_, _ = ds.PoolGet()
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock detected: PoolGet and concurrent writer did not complete within timeout")
	}
}

func TestPool(t *testing.T) {
	pool1Selector := map[string]string{"app": "vllm_v1"}
	pool1 := testutil.MakeInferencePool("pool1").
		Namespace("default").
		Selector(pool1Selector).ObjRef()
	tests := []struct {
		name            string
		inferencePool   *v1.InferencePool
		labels          map[string]string
		wantSynced      bool
		wantPool        *v1.InferencePool
		wantErr         error
		wantLabelsMatch bool
	}{
		{
			name:            "Ready when InferencePool exists in data store",
			inferencePool:   pool1,
			labels:          pool1Selector,
			wantSynced:      true,
			wantPool:        pool1,
			wantLabelsMatch: true,
		},
		{
			name:            "Labels not matched",
			inferencePool:   pool1,
			labels:          map[string]string{"app": "vllm_v2"},
			wantSynced:      true,
			wantPool:        pool1,
			wantLabelsMatch: false,
		},
		{
			name:       "Not ready when InferencePool is nil in data store",
			wantErr:    errPoolNotSynced,
			wantSynced: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set up the scheme.
			scheme := runtime.NewScheme()
			_ = clientgoscheme.AddToScheme(scheme)
			fakeClient := fake.NewClientBuilder().
				WithScheme(scheme).
				Build()

			ds := NewDatastore()
			_ = ds.PoolSet(context.Background(), fakeClient, inferencePoolToEndpointPool(tt.inferencePool))
			gotPool, gotErr := ds.PoolGet()
			if diff := cmp.Diff(tt.wantErr, gotErr, cmpopts.EquateErrors()); diff != "" {
				t.Errorf("Unexpected error diff (+got/-want): %s", diff)
			}
			if diff := cmp.Diff(inferencePoolToEndpointPool(tt.wantPool), gotPool); diff != "" {
				t.Errorf("Unexpected pool diff (+got/-want): %s", diff)
			}
			gotSynced := ds.PoolHasSynced()
			if diff := cmp.Diff(tt.wantSynced, gotSynced); diff != "" {
				t.Errorf("Unexpected synced diff (+got/-want): %s", diff)
			}
			if tt.labels != nil {
				gotLabelsMatch := ds.PoolLabelsMatch(tt.labels)
				if diff := cmp.Diff(tt.wantLabelsMatch, gotLabelsMatch); diff != "" {
					t.Errorf("Unexpected labels match diff (+got/-want): %s", diff)
				}
			}
		})
	}
}

func TestPoolSetRetriesFailedResync(t *testing.T) {
	pool := &EndpointPool{
		Namespace:   "default",
		Selector:    map[string]string{"app": "vllm"},
		TargetPorts: []int{8001},
	}
	tests := []struct {
		name        string
		initialPool *EndpointPool
	}{
		{name: "initial sync"},
		{
			name: "selector update",
			initialPool: &EndpointPool{
				Namespace: "default", Selector: map[string]string{"app": "other"}, TargetPorts: []int{8001},
			},
		},
		{
			name: "target port update",
			initialPool: &EndpointPool{
				Namespace: "default", Selector: map[string]string{"app": "vllm"}, TargetPorts: []int{8000},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			readyPod := testutil.MakePod("pod1").Namespace("default").
				Labels(map[string]string{"app": "vllm"}).ReadyCondition().ObjRef()
			otherPod := testutil.MakePod("pod2").Namespace("default").
				Labels(map[string]string{"app": "other"}).ReadyCondition().ObjRef()
			scheme := runtime.NewScheme()
			if err := clientgoscheme.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			failList := false
			reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(readyPod, otherPod).
				WithInterceptorFuncs(interceptor.Funcs{
					List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
						if failList {
							failList = false
							return apierrors.NewServiceUnavailable("temporary list failure")
						}
						return c.List(ctx, list, opts...)
					},
				}).Build()
			ds := NewDatastore()
			if err := ds.PoolSet(ctx, reader, tt.initialPool); err != nil {
				t.Fatal(err)
			}
			beforePool, beforeErr := ds.PoolGet()
			if beforePool != nil {
				beforePool = &EndpointPool{
					Namespace:   beforePool.Namespace,
					Selector:    maps.Clone(beforePool.Selector),
					TargetPorts: append([]int(nil), beforePool.TargetPorts...),
				}
			}
			beforeSynced := ds.PoolHasSynced()
			beforeEndpoints := ds.PodList(AllPodsPredicate)
			for i, endpoint := range beforeEndpoints {
				snapshot := *endpoint
				beforeEndpoints[i] = &snapshot
			}
			failList = true
			if err := ds.PoolSet(ctx, reader, pool); !apierrors.IsServiceUnavailable(err) {
				t.Fatalf("expected temporary list failure, got %v", err)
			}
			afterPool, afterErr := ds.PoolGet()
			if diff := cmp.Diff(beforePool, afterPool); diff != "" {
				t.Errorf("failed resync changed pool (-before/+after): %s", diff)
			}
			if diff := cmp.Diff(beforeErr, afterErr, cmpopts.EquateErrors()); diff != "" {
				t.Errorf("failed resync changed pool error (-before/+after): %s", diff)
			}
			if synced := ds.PoolHasSynced(); synced != beforeSynced {
				t.Errorf("failed resync changed sync state: got %v, want %v", synced, beforeSynced)
			}
			if diff := cmp.Diff(beforeEndpoints, ds.PodList(AllPodsPredicate)); diff != "" {
				t.Errorf("failed resync changed endpoints (-before/+after): %s", diff)
			}
			if err := ds.PoolSet(ctx, reader, pool); err != nil {
				t.Fatalf("retry failed: %v", err)
			}
			endpoints := ds.PodList(AllPodsPredicate)
			if len(endpoints) != 1 || endpoints[0].PodName != readyPod.Name || endpoints[0].Port != "8001" {
				t.Fatalf("retry did not sync updated endpoints: %+v", endpoints)
			}
		})
	}
}

var (
	pod1 = &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pod1",
		},
	}
	pod2 = &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pod2",
		},
	}
	inferencePool = &v1.InferencePool{
		Spec: v1.InferencePoolSpec{
			TargetPorts: []v1.Port{{Number: v1.PortNumber(int32(8000))}},
		},
	}
	inferencePoolMultiTarget = &v1.InferencePool{
		Spec: v1.InferencePoolSpec{
			TargetPorts: []v1.Port{{Number: v1.PortNumber(int32(8000))}, {Number: v1.PortNumber(int32(8001))}},
		},
	}

	inferencePoolTargetPort       = strconv.Itoa(int(inferencePool.Spec.TargetPorts[0].Number))
	inferencePoolMultiTargetPort0 = strconv.Itoa(int(inferencePoolMultiTarget.Spec.TargetPorts[0].Number))
	inferencePoolMultiTargetPort1 = strconv.Itoa(int(inferencePoolMultiTarget.Spec.TargetPorts[1].Number))
)

func TestPods(t *testing.T) {
	tests := []struct {
		name         string
		op           func(ctx context.Context, ds Datastore)
		existingPods []*corev1.Pod
		wantPods     []*corev1.Pod
	}{
		{
			name:         "Add new pod, no existing pods, should add",
			existingPods: []*corev1.Pod{},
			wantPods:     []*corev1.Pod{pod1},
			op: func(ctx context.Context, ds Datastore) {
				ds.PodUpdateOrAddIfNotExist(ctx, pod1)
			},
		},
		{
			name:         "Add new pod, with existing pods, should add",
			existingPods: []*corev1.Pod{pod1},
			wantPods:     []*corev1.Pod{pod1, pod2},
			op: func(ctx context.Context, ds Datastore) {
				ds.PodUpdateOrAddIfNotExist(ctx, pod2)
			},
		},
		{
			name:         "Delete the pod",
			existingPods: []*corev1.Pod{pod1, pod2},
			wantPods:     []*corev1.Pod{pod1},
			op: func(_ context.Context, ds Datastore) {
				ds.PodDelete(pod2.Name)
			},
		},
		{
			name:         "Delete the pod that doesn't exist",
			existingPods: []*corev1.Pod{pod1},
			wantPods:     []*corev1.Pod{pod1},
			op: func(_ context.Context, ds Datastore) {
				ds.PodDelete(pod2.Name)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			ds := NewDatastore()
			fakeClient := fake.NewFakeClient()
			if err := ds.PoolSet(ctx, fakeClient, inferencePoolToEndpointPool(inferencePool)); err != nil {
				t.Error(err)
			}
			for _, pod := range test.existingPods {
				ds.PodUpdateOrAddIfNotExist(ctx, pod)
			}

			test.op(ctx, ds)
			pods := ds.PodList(AllPodsPredicate)
			gotPods := make([]*corev1.Pod, 0, len(pods))
			for _, pm := range pods {
				pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: pm.PodName, Namespace: pm.NamespacedName.Namespace}, Status: corev1.PodStatus{PodIP: pm.Address}}
				gotPods = append(gotPods, pod)
			}
			if !cmp.Equal(gotPods, test.wantPods, cmpopts.SortSlices(func(a, b *corev1.Pod) bool { return a.Name < b.Name })) {
				t.Errorf("got (%v) != want (%v);", gotPods, test.wantPods)
			}
		})
	}
}

func TestTargetPortsChange(t *testing.T) {
	// Create pods that are ready
	readyPod1 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pod1",
			Namespace: "default",
			Labels:    map[string]string{"app": "vllm"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{
				{Type: corev1.PodReady, Status: corev1.ConditionTrue},
			},
			PodIP: "10.0.0.1",
		},
	}

	tests := []struct {
		name                   string
		initialTargetPorts     []v1.Port
		updatedTargetPorts     []v1.Port
		wantEndpointCountAfter int
		wantEndpointNames      []string
	}{
		{
			name:                   "Shrink from 2 ports to 1 port removes orphaned rank",
			initialTargetPorts:     []v1.Port{{Number: 8000}, {Number: 8001}},
			updatedTargetPorts:     []v1.Port{{Number: 8000}},
			wantEndpointCountAfter: 1,
			wantEndpointNames:      []string{"pod1-rank-0"},
		},
		{
			name:                   "Shrink from 3 ports to 1 port removes multiple orphaned ranks",
			initialTargetPorts:     []v1.Port{{Number: 8000}, {Number: 8001}, {Number: 8002}},
			updatedTargetPorts:     []v1.Port{{Number: 8000}},
			wantEndpointCountAfter: 1,
			wantEndpointNames:      []string{"pod1-rank-0"},
		},
		{
			name:                   "Expand from 1 port to 2 ports adds new rank",
			initialTargetPorts:     []v1.Port{{Number: 8000}},
			updatedTargetPorts:     []v1.Port{{Number: 8000}, {Number: 8001}},
			wantEndpointCountAfter: 2,
			wantEndpointNames:      []string{"pod1-rank-0", "pod1-rank-1"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			_ = clientgoscheme.AddToScheme(scheme)
			_ = corev1.AddToScheme(scheme)

			// Create fake client with the pod
			fakeClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(readyPod1).
				Build()

			ds := NewDatastore()

			// Set initial pool with multiple target ports
			initialPool := testutil.MakeInferencePool("test-pool").
				Namespace("default").
				Selector(map[string]string{"app": "vllm"}).ObjRef()
			initialPool.Spec.TargetPorts = test.initialTargetPorts

			if err := ds.PoolSet(ctx, fakeClient, inferencePoolToEndpointPool(initialPool)); err != nil {
				t.Fatalf("Failed to set initial pool: %v", err)
			}

			// Verify initial endpoint count
			initialEndpoints := ds.PodList(AllPodsPredicate)
			if len(initialEndpoints) != len(test.initialTargetPorts) {
				t.Errorf("Initial endpoint count: got %d, want %d", len(initialEndpoints), len(test.initialTargetPorts))
			}

			// Update pool with different target ports
			updatedPool := testutil.MakeInferencePool("test-pool").
				Namespace("default").
				Selector(map[string]string{"app": "vllm"}).ObjRef()
			updatedPool.Spec.TargetPorts = test.updatedTargetPorts

			if err := ds.PoolSet(ctx, fakeClient, inferencePoolToEndpointPool(updatedPool)); err != nil {
				t.Fatalf("Failed to set updated pool: %v", err)
			}

			// Verify orphaned ranks are removed
			finalEndpoints := ds.PodList(AllPodsPredicate)
			if len(finalEndpoints) != test.wantEndpointCountAfter {
				t.Errorf("Final endpoint count: got %d, want %d", len(finalEndpoints), test.wantEndpointCountAfter)
			}

			// Verify endpoint names
			gotNames := make([]string, 0, len(finalEndpoints))
			for _, ep := range finalEndpoints {
				gotNames = append(gotNames, ep.NamespacedName.Name)
			}
			if diff := cmp.Diff(test.wantEndpointNames, gotNames, cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
				t.Errorf("Endpoint names mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestEndpointMetadata(t *testing.T) {
	type endpointMetadata struct {
		NamespacedName types.NamespacedName
		PodName        string
		Address        string
		Port           string
		MetricsHost    string
	}
	tests := []struct {
		name              string
		op                func(ctx context.Context, ds Datastore)
		pool              *v1.InferencePool
		existingPods      []*corev1.Pod
		wantEndpointMetas []*endpointMetadata
	}{
		{
			name:         "Add new pod, no existing pods, should add",
			existingPods: []*corev1.Pod{},
			wantEndpointMetas: []*endpointMetadata{
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-0",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolTargetPort,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolTargetPort),
				},
			},
			op: func(ctx context.Context, ds Datastore) {
				ds.PodUpdateOrAddIfNotExist(ctx, pod1)
			},
			pool: inferencePool,
		},
		{
			name:         "Add new pod, no existing pods, should add, multiple target ports",
			existingPods: []*corev1.Pod{},
			wantEndpointMetas: []*endpointMetadata{
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-0",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolMultiTargetPort0,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort0),
				},
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-1",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolMultiTargetPort1,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort1),
				},
			},
			op: func(ctx context.Context, ds Datastore) {
				ds.PodUpdateOrAddIfNotExist(ctx, pod1)
			},
			pool: inferencePoolMultiTarget,
		},
		{
			name:         "Add new pod, with existing pods, should add, multiple target ports",
			existingPods: []*corev1.Pod{pod1},
			wantEndpointMetas: []*endpointMetadata{
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-0",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolMultiTargetPort0,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort0),
				},
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-1",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolMultiTargetPort1,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort1),
				},
				{
					NamespacedName: types.NamespacedName{
						Name:      pod2.Name + "-rank-0",
						Namespace: pod2.Namespace,
					},

					PodName:     pod2.Name,
					Address:     pod2.Status.PodIP,
					Port:        inferencePoolMultiTargetPort0,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort0),
				},
				{
					NamespacedName: types.NamespacedName{
						Name:      pod2.Name + "-rank-1",
						Namespace: pod2.Namespace,
					},

					PodName:     pod2.Name,
					Address:     pod2.Status.PodIP,
					Port:        inferencePoolMultiTargetPort1,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort1),
				},
			},
			op: func(ctx context.Context, ds Datastore) {
				ds.PodUpdateOrAddIfNotExist(ctx, pod2)
			},
			pool: inferencePoolMultiTarget,
		},
		{
			name:         "Delete the pod, multiple target ports",
			existingPods: []*corev1.Pod{pod1, pod2},
			wantEndpointMetas: []*endpointMetadata{
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-0",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolMultiTargetPort0,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort0),
				},
				{
					NamespacedName: types.NamespacedName{
						Name:      pod1.Name + "-rank-1",
						Namespace: pod1.Namespace,
					},

					PodName:     pod1.Name,
					Address:     pod1.Status.PodIP,
					Port:        inferencePoolMultiTargetPort1,
					MetricsHost: net.JoinHostPort(pod1.Status.PodIP, inferencePoolMultiTargetPort1),
				},
			},
			op: func(_ context.Context, ds Datastore) {
				ds.PodDelete(pod2.Name)
			},
			pool: inferencePoolMultiTarget,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			ds := NewDatastore()
			fakeClient := fake.NewFakeClient()
			if err := ds.PoolSet(ctx, fakeClient, inferencePoolToEndpointPool(test.pool)); err != nil {
				t.Error(err)
			}
			for _, pod := range test.existingPods {
				ds.PodUpdateOrAddIfNotExist(ctx, pod)
			}

			test.op(ctx, ds)
			pods := ds.PodList(AllPodsPredicate)
			gotMetadata := make([]*endpointMetadata, 0, len(pods))
			for _, pm := range pods {
				gotMetadata = append(gotMetadata, &endpointMetadata{
					NamespacedName: pm.NamespacedName,
					PodName:        pm.PodName,
					Address:        pm.Address,
					Port:           pm.Port,
					MetricsHost:    net.JoinHostPort(pm.Address, pm.Port),
				})
			}
			if diff := cmp.Diff(test.wantEndpointMetas, gotMetadata, cmpopts.SortSlices(func(a, b *endpointMetadata) bool { return a.NamespacedName.Name < b.NamespacedName.Name })); diff != "" {
				t.Errorf("ConvertTo() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPodUpdateOrAddIfNotExist_ConcurrentPoolSet verifies that PodUpdateOrAddIfNotExist
// does not race with PoolSet. Before the fix, PodUpdateOrAddIfNotExist read ds.pool
// without holding ds.mu, which could panic or corrupt data when PoolSet concurrently
// replaces ds.pool under the write lock.
// Run with: go test -race -run TestPodUpdateOrAddIfNotExist_ConcurrentPoolSet
func TestPodUpdateOrAddIfNotExist_ConcurrentPoolSet(t *testing.T) {
	t.Run("ConcurrentPoolSet", func(_ *testing.T) {
		scheme := runtime.NewScheme()
		_ = clientgoscheme.AddToScheme(scheme)
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

		ctx := context.Background()
		ds := NewDatastore()

		pool := inferencePoolToEndpointPool(
			testutil.MakeInferencePool("pool1").
				Namespace("default").
				Selector(map[string]string{"app": "vllm"}).
				TargetPorts(8000).ObjRef(),
		)
		_ = ds.PoolSet(ctx, fakeClient, pool)

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod1",
				Namespace: "default",
				Labels:    map[string]string{"app": "vllm"},
			},
			Status: corev1.PodStatus{
				PodIP: "10.0.0.1",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		}

		var wg sync.WaitGroup
		wg.Add(2)

		// Goroutine 1: repeatedly call PoolSet (including nil to simulate reset).
		go func() {
			defer wg.Done()
			for range 500 {
				_ = ds.PoolSet(ctx, fakeClient, pool)
				_ = ds.PoolSet(ctx, fakeClient, nil)
				_ = ds.PoolSet(ctx, fakeClient, pool)
			}
		}()

		// Goroutine 2: repeatedly call PodUpdateOrAddIfNotExist.
		go func() {
			defer wg.Done()
			for range 1000 {
				ds.PodUpdateOrAddIfNotExist(ctx, pod)
			}
		}()

		wg.Wait()
	})
}
