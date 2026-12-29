// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package podmutation_test

import (
	"context"
	"encoding/json"
	"testing"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kubectl/pkg/scheme"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/aws/amazon-cloudwatch-agent-operator/internal/config"
	. "github.com/aws/amazon-cloudwatch-agent-operator/internal/webhook/podmutation"
)

// podWithRecentFields sets Pod fields added in Kubernetes 1.38 (KEP-5936 user/defaultUser,
// KEP-5502 emptyDir mode, KEP-5999 httpGet protocol, KEP-4939 grpc mode). The webhook must
// keep them even when the compiled k8s.io/api types do not know them.
const podWithRecentFields = `{
  "apiVersion": "v1",
  "kind": "Pod",
  "metadata": {"name": "recent-fields", "namespace": "default"},
  "spec": {
    "containers": [
      {
        "name": "h2c",
        "image": "busybox",
        "readinessProbe": {"httpGet": {"path": "/healthz", "port": 8080, "protocol": "HTTP2"}}
      },
      {
        "name": "grpc",
        "image": "busybox",
        "readinessProbe": {"grpc": {"port": 9090, "mode": "TLS"}}
      }
    ],
    "volumes": [
      {"name": "cm", "configMap": {"name": "cm", "defaultUser": 1000, "items": [{"key": "a", "path": "a", "user": 1001}]}},
      {"name": "secret", "secret": {"secretName": "s", "defaultUser": 1000, "items": [{"key": "a", "path": "a", "user": 1001}]}},
      {"name": "dapi", "downwardAPI": {"defaultUser": 1000, "items": [{"path": "name", "fieldRef": {"fieldPath": "metadata.name"}, "user": 1002}]}},
      {"name": "proj", "projected": {"defaultUser": 1000, "sources": [{"serviceAccountToken": {"path": "token", "user": 1003}}]}},
      {"name": "scratch", "emptyDir": {"mode": 488}}
    ]
  }
}`

// fieldMutator makes the kind of edits the real mutators make: it adds an annotation and
// appends an env var to an existing container.
type fieldMutator struct{}

func (fieldMutator) Mutate(_ context.Context, _ corev1.Namespace, pod corev1.Pod) (corev1.Pod, error) {
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations["test.cloudwatch.aws.amazon.com/mutated"] = "true"
	pod.Spec.Containers[0].Env = append(pod.Spec.Containers[0].Env, corev1.EnvVar{Name: "INJECTED", Value: "1"})
	return pod, nil
}

// applyPatch applies the webhook's patch to the raw request object, as the API server does.
func applyPatch(t *testing.T, raw []byte, res admission.Response) map[string]any {
	t.Helper()
	ops, err := json.Marshal(res.Patches)
	require.NoError(t, err)
	patch, err := jsonpatch.DecodePatch(ops)
	require.NoError(t, err)
	patched, err := patch.Apply(raw)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(patched, &out))
	return out
}

func get(t *testing.T, obj any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch key := p.(type) {
		case string:
			m, ok := obj.(map[string]any)
			require.True(t, ok, "expected object at %v", path)
			obj = m[key]
		case int:
			l, ok := obj.([]any)
			require.True(t, ok && len(l) > key, "expected list at %v", path)
			obj = l[key]
		}
	}
	return obj
}

// assertRecentPodFields checks the 1.38 fields in a pod spec (a Pod's or a pod template's).
func assertRecentPodFields(t *testing.T, spec any) {
	t.Helper()
	assert.Equal(t, "HTTP2", get(t, spec, "containers", 0, "readinessProbe", "httpGet", "protocol"))
	assert.Equal(t, "TLS", get(t, spec, "containers", 1, "readinessProbe", "grpc", "mode"))
	assert.EqualValues(t, 1000, get(t, spec, "volumes", 0, "configMap", "defaultUser"))
	assert.EqualValues(t, 1001, get(t, spec, "volumes", 0, "configMap", "items", 0, "user"))
	assert.EqualValues(t, 1000, get(t, spec, "volumes", 1, "secret", "defaultUser"))
	assert.EqualValues(t, 1001, get(t, spec, "volumes", 1, "secret", "items", 0, "user"))
	assert.EqualValues(t, 1000, get(t, spec, "volumes", 2, "downwardAPI", "defaultUser"))
	assert.EqualValues(t, 1002, get(t, spec, "volumes", 2, "downwardAPI", "items", 0, "user"))
	assert.EqualValues(t, 1000, get(t, spec, "volumes", 3, "projected", "defaultUser"))
	assert.EqualValues(t, 1003, get(t, spec, "volumes", 3, "projected", "sources", 0, "serviceAccountToken", "user"))
	assert.EqualValues(t, 488, get(t, spec, "volumes", 4, "emptyDir", "mode"))
}

func TestHandlePreservesRecentPodFields(t *testing.T) {
	for _, op := range []admv1.Operation{admv1.Create, admv1.Update} {
		t.Run(string(op), func(t *testing.T) {
			handler := NewWebhookHandler(config.New(), logger, admission.NewDecoder(scheme.Scheme), k8sClient, []PodMutator{fieldMutator{}})
			raw := []byte(podWithRecentFields)
			req := admission.Request{
				AdmissionRequest: admv1.AdmissionRequest{
					Operation: op,
					Namespace: "default",
					Object:    runtime.RawExtension{Raw: raw},
					OldObject: runtime.RawExtension{Raw: raw},
				},
			}

			res := handler.Handle(context.Background(), req)

			require.True(t, res.Allowed, "unexpected result: %+v", res.Result)
			require.Nil(t, res.Result, "handler returned an error response")
			for _, p := range res.Patches {
				assert.NotEqual(t, "remove", p.Operation, "patch removes %s", p.Path)
			}
			patched := applyPatch(t, raw, res)
			assertRecentPodFields(t, get(t, patched, "spec"))
			// The mutation itself must still be applied.
			assert.Equal(t, "true", get(t, patched, "metadata", "annotations", "test.cloudwatch.aws.amazon.com/mutated"))
			assert.Equal(t, "INJECTED", get(t, patched, "spec", "containers", 0, "env", 0, "name"))
		})
	}
}
