// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package workloadmutation

import (
	"context"
	"encoding/json"
	"testing"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kubectl/pkg/scheme"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/aws/amazon-cloudwatch-agent-operator/pkg/instrumentation"
	"github.com/aws/amazon-cloudwatch-agent-operator/pkg/instrumentation/auto"
)

// deploymentWithRecentFields has a pod template that sets Pod fields added in Kubernetes 1.38
// (KEP-5936 defaultUser/user, KEP-5502 emptyDir mode, KEP-5999 httpGet protocol). The webhook
// must keep them even when the compiled k8s.io/api types do not know them.
const deploymentWithRecentFields = `{
  "apiVersion": "apps/v1",
  "kind": "Deployment",
  "metadata": {"name": "recent-fields", "namespace": "default"},
  "spec": {
    "selector": {"matchLabels": {"app": "recent-fields"}},
    "template": {
      "metadata": {"labels": {"app": "recent-fields"}},
      "spec": {
        "containers": [
          {
            "name": "app",
            "image": "busybox",
            "readinessProbe": {"httpGet": {"path": "/healthz", "port": 8080, "protocol": "HTTP2"}}
          }
        ],
        "volumes": [
          {"name": "cm", "configMap": {"name": "cm", "defaultUser": 1000, "items": [{"key": "a", "path": "a", "user": 1001}]}},
          {"name": "scratch", "emptyDir": {"mode": 488}}
        ]
      }
    }
  }
}`

func TestHandlePreservesRecentPodTemplateFields(t *testing.T) {
	for _, op := range []admv1.Operation{admv1.Create, admv1.Update} {
		t.Run(string(op), func(t *testing.T) {
			// Auto-annotate this Deployment for Java, so the webhook makes a real change.
			mutators := auto.NewAnnotationMutators(
				k8sClient,
				k8sClient,
				logr.Logger{},
				auto.AnnotationConfig{Java: auto.AnnotationResources{Deployments: []string{"default/recent-fields"}}},
				instrumentation.NewTypeSet(instrumentation.TypeJava),
			)
			handler := NewWebhookHandler(admission.NewDecoder(scheme.Scheme), mutators)
			raw := []byte(deploymentWithRecentFields)
			req := admission.Request{
				AdmissionRequest: admv1.AdmissionRequest{
					Operation: op,
					Kind:      metav1.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
					Namespace: "default",
					Object:    runtime.RawExtension{Raw: raw},
					OldObject: runtime.RawExtension{Raw: raw},
				},
			}

			res := handler.Handle(context.Background(), req)

			require.True(t, res.Allowed, "unexpected result: %+v", res.Result)
			require.Nil(t, res.Result, "handler returned an error response")
			require.NotEmpty(t, res.Patches, "expected the auto-annotation patch")
			for _, p := range res.Patches {
				assert.NotEqual(t, "remove", p.Operation, "patch removes %s", p.Path)
			}

			ops, err := json.Marshal(res.Patches)
			require.NoError(t, err)
			patch, err := jsonpatch.DecodePatch(ops)
			require.NoError(t, err)
			patched, err := patch.Apply(raw)
			require.NoError(t, err)
			var out struct {
				Spec struct {
					Template struct {
						Metadata struct {
							Annotations map[string]string `json:"annotations"`
						} `json:"metadata"`
						Spec struct {
							Containers []struct {
								ReadinessProbe struct {
									HTTPGet map[string]any `json:"httpGet"`
								} `json:"readinessProbe"`
							} `json:"containers"`
							Volumes []map[string]any `json:"volumes"`
						} `json:"spec"`
					} `json:"template"`
				} `json:"spec"`
			}
			require.NoError(t, json.Unmarshal(patched, &out))
			tmpl := out.Spec.Template

			assert.Equal(t, "HTTP2", tmpl.Spec.Containers[0].ReadinessProbe.HTTPGet["protocol"])
			configMap := tmpl.Spec.Volumes[0]["configMap"].(map[string]any)
			assert.EqualValues(t, 1000, configMap["defaultUser"])
			assert.EqualValues(t, 1001, configMap["items"].([]any)[0].(map[string]any)["user"])
			assert.EqualValues(t, 488, tmpl.Spec.Volumes[1]["emptyDir"].(map[string]any)["mode"])
			// The auto-annotation itself must still be applied.
			assert.NotEmpty(t, tmpl.Metadata.Annotations, "auto-annotation missing from pod template")
		})
	}
}
