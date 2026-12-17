// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package podmutation_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admv1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kubectl/pkg/scheme"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/aws/amazon-cloudwatch-agent-operator/internal/config"
	. "github.com/aws/amazon-cloudwatch-agent-operator/internal/webhook/podmutation"
)

// The handler decodes the pod into the typed corev1.Pod and returns a patch computed
// against the raw request, so any Pod field missing from the compiled k8s.io/api is
// turned into a "remove" operation. This pod sets fields that are enabled by default
// in Kubernetes 1.38; the handler must leave all of them untouched.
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

func TestHandlePreservesRecentPodFields(t *testing.T) {
	cfg := config.New()
	decoder := admission.NewDecoder(scheme.Scheme)
	// No mutators: any patch operation can only come from decoding and re-encoding the pod.
	handler := NewWebhookHandler(cfg, logger, decoder, k8sClient, []PodMutator{})

	req := admission.Request{
		AdmissionRequest: admv1.AdmissionRequest{
			Namespace: "default",
			Object:    runtime.RawExtension{Raw: []byte(podWithRecentFields)},
		},
	}

	res := handler.Handle(context.Background(), req)

	require.True(t, res.Allowed, "unexpected result: %+v", res.Result)
	require.Nil(t, res.Result, "handler returned an error response")
	for _, op := range res.Patches {
		assert.NotEqual(t, "remove", op.Operation, "patch removes %s", op.Path)
		for _, field := range []string{"defaultUser", "/user", "/mode", "/protocol"} {
			assert.False(t, strings.Contains(op.Path, field), "patch touches %s: %+v", field, op)
		}
	}
}
