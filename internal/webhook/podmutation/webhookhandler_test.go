// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package podmutation_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kubectl/pkg/scheme"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/aws/amazon-cloudwatch-agent-operator/internal/config"
	. "github.com/aws/amazon-cloudwatch-agent-operator/internal/webhook/podmutation"
	"github.com/aws/amazon-cloudwatch-agent-operator/pkg/sidecar"
)

var logger = logf.Log.WithName("unit-tests")

func TestFailOnInvalidRequest(t *testing.T) {
	// we use a typical Go table-test instad of Ginkgo's DescribeTable because we need to
	// do an assertion during the declaration of the table params, which isn't supported (yet?)
	for _, tt := range []struct {
		req      admission.Request
		name     string
		expected int32
		allowed  bool
	}{
		{
			name:     "empty payload",
			req:      admission.Request{},
			expected: http.StatusBadRequest,
			allowed:  false,
		},
		{
			name: "namespace doesn't exist",
			req: func() admission.Request {
				pod := corev1.Pod{}
				encoded, err := json.Marshal(pod)
				require.NoError(t, err)

				return admission.Request{
					AdmissionRequest: admv1.AdmissionRequest{
						Namespace: "non-existing",
						Object: runtime.RawExtension{
							Raw: encoded,
						},
					},
				}
			}(),
			expected: http.StatusInternalServerError,
			allowed:  true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// prepare
			cfg := config.New()
			decoder := admission.NewDecoder(scheme.Scheme)
			injector := NewWebhookHandler(cfg, logger, decoder, k8sClient, []PodMutator{sidecar.NewMutator(logger, cfg, k8sClient)})

			// test
			res := injector.Handle(context.Background(), tt.req)

			// verify
			assert.Equal(t, tt.allowed, res.Allowed)
			assert.NotNil(t, res.Result)
			assert.Equal(t, tt.expected, res.Result.Code)
		})
	}
}

// addInitContainerMutator adds an init container, like the instrumentation mutators do.
type addInitContainerMutator struct{}

func (addInitContainerMutator) Mutate(_ context.Context, _ corev1.Namespace, pod corev1.Pod) (corev1.Pod, error) {
	pod.Spec.InitContainers = append(pod.Spec.InitContainers, corev1.Container{Name: "injected-init", Image: "injected:latest"})
	return pod, nil
}

func TestMutatesOnlyOnCreate(t *testing.T) {
	pod := corev1.Pod{}
	pod.Name = "app"
	pod.Namespace = "default"
	pod.Labels = map[string]string{"role": "standby"}
	pod.Spec.Containers = []corev1.Container{{Name: "app", Image: "app:latest"}}
	oldPod, err := json.Marshal(pod)
	require.NoError(t, err)

	pod.Labels["role"] = "active"
	newPod, err := json.Marshal(pod)
	require.NoError(t, err)

	for _, tt := range []struct {
		name        string
		operation   admv1.Operation
		oldObject   []byte
		wantPatches bool
	}{
		{name: "create", operation: admv1.Create, wantPatches: true},
		{name: "update", operation: admv1.Update, oldObject: oldPod, wantPatches: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.New()
			decoder := admission.NewDecoder(scheme.Scheme)
			handler := NewWebhookHandler(cfg, logger, decoder, k8sClient, []PodMutator{addInitContainerMutator{}})

			res := handler.Handle(context.Background(), admission.Request{
				AdmissionRequest: admv1.AdmissionRequest{
					Operation: tt.operation,
					Namespace: "default",
					Object:    runtime.RawExtension{Raw: newPod},
					OldObject: runtime.RawExtension{Raw: tt.oldObject},
				},
			})

			assert.True(t, res.Allowed)
			if tt.wantPatches {
				assert.NotEmpty(t, res.Patches)
			} else {
				assert.Empty(t, res.Patches)
			}
		})
	}
}
