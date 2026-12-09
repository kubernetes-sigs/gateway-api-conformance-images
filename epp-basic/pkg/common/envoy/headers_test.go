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

package envoy

import (
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
)

func TestGetHeaderValue(t *testing.T) {
	tests := []struct {
		name     string
		header   *corev3.HeaderValue
		expected string
	}{
		{
			name:     "RawValue takes precedence over Value",
			header:   &corev3.HeaderValue{Key: "x-test", RawValue: []byte("raw"), Value: "str"},
			expected: "raw",
		},
		{
			name:     "Falls back to Value when RawValue is empty",
			header:   &corev3.HeaderValue{Key: "x-test", Value: "str"},
			expected: "str",
		},
		{
			name:     "Nil header returns empty string",
			header:   nil,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetHeaderValue(tt.header); got != tt.expected {
				t.Errorf("GetHeaderValue() = %q, want %q", got, tt.expected)
			}
		})
	}
}
