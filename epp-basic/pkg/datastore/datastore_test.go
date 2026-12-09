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
	"net"
	"strconv"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestPoolLabelsMatch(t *testing.T) {
	ds := NewDatastore(EndpointPool{Selector: map[string]string{"app": "vllm_v1"}})
	tests := []struct {
		name            string
		labels          map[string]string
		wantLabelsMatch bool
	}{
		{
			name:            "Labels matched",
			labels:          map[string]string{"app": "vllm_v1"},
			wantLabelsMatch: true,
		},
		{
			name:            "Labels not matched",
			labels:          map[string]string{"app": "vllm_v2"},
			wantLabelsMatch: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ds.PoolLabelsMatch(tt.labels); got != tt.wantLabelsMatch {
				t.Errorf("PoolLabelsMatch() = %v, want %v", got, tt.wantLabelsMatch)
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
	inferencePool            = EndpointPool{TargetPorts: []int{8000}}
	inferencePoolMultiTarget = EndpointPool{TargetPorts: []int{8000, 8001}}

	inferencePoolTargetPort       = strconv.Itoa(inferencePool.TargetPorts[0])
	inferencePoolMultiTargetPort0 = strconv.Itoa(inferencePoolMultiTarget.TargetPorts[0])
	inferencePoolMultiTargetPort1 = strconv.Itoa(inferencePoolMultiTarget.TargetPorts[1])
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
			ds := NewDatastore(inferencePool)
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
		pool              EndpointPool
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
			ds := NewDatastore(test.pool)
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
