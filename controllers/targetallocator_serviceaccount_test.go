// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/aws/amazon-cloudwatch-agent-operator/apis/v1alpha1"
	"github.com/aws/amazon-cloudwatch-agent-operator/internal/config"
	"github.com/aws/amazon-cloudwatch-agent-operator/internal/manifests"
	"github.com/aws/amazon-cloudwatch-agent-operator/internal/manifests/targetallocator"
)

const testNamespace = "amazon-cloudwatch"

func targetAllocatorAgent(name string, uid types.UID, serviceAccount string) *v1alpha1.AmazonCloudWatchAgent {
	return &v1alpha1.AmazonCloudWatchAgent{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace, UID: uid},
		Spec: v1alpha1.AmazonCloudWatchAgentSpec{
			Prometheus: v1alpha1.PrometheusConfig{Config: &v1alpha1.AnyConfig{Object: map[string]interface{}{
				"scrape_configs": []interface{}{},
			}}},
			TargetAllocator: v1alpha1.AmazonCloudWatchAgentTargetAllocator{
				Enabled:        true,
				ServiceAccount: serviceAccount,
			},
		},
	}
}

// reconcileTargetAllocator applies an agent's Target Allocator objects the way Reconcile does,
// including pruning the objects the agent owns that are no longer desired.
func reconcileTargetAllocator(t *testing.T, r *AmazonCloudWatchAgentReconciler, agent *v1alpha1.AmazonCloudWatchAgent) {
	t.Helper()
	params := manifests.Params{
		OtelCol: *agent,
		Config:  config.New(config.WithTargetAllocatorImage("target-allocator:1.0.0")),
		Log:     logr.Discard(),
		Scheme:  r.scheme,
	}
	desired, err := targetallocator.Build(params)
	require.NoError(t, err)
	require.NoError(t, reconcileDesiredObjectsWPrune(context.Background(), r.Client, logr.Discard(), *agent, r.scheme, desired, r.findCloudWatchAgentOwnedObjects))
}

func newTestReconciler(t *testing.T, objects ...client.Object) *AmazonCloudWatchAgentReconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, v1alpha1.AddToScheme(scheme))
	// The fake client leaves UIDs empty; the API server sets them, and pruning matches objects by UID.
	created := 0
	assignUID := func(obj client.Object) {
		if obj.GetUID() == "" {
			created++
			obj.SetUID(types.UID(fmt.Sprintf("uid-%d", created)))
		}
	}
	for _, obj := range objects {
		assignUID(obj)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			assignUID(obj)
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	return &AmazonCloudWatchAgentReconciler{Client: c, scheme: scheme, log: logr.Discard()}
}

func serviceAccountVersions(t *testing.T, c client.Client) map[string]string {
	t.Helper()
	var list corev1.ServiceAccountList
	require.NoError(t, c.List(context.Background(), &list, client.InNamespace(testNamespace)))
	versions := map[string]string{}
	for _, sa := range list.Items {
		versions[sa.Name] = sa.ResourceVersion
	}
	return versions
}

func TestTargetAllocatorServiceAccountsAreStableAcrossReconciles(t *testing.T) {
	node := targetAllocatorAgent("cloudwatch-agent", "uid-node", "")
	scraper := targetAllocatorAgent("cloudwatch-agent-cluster-scraper", "uid-scraper", "")
	// The ServiceAccount every Target Allocator shared before, last written by the node agent.
	shared := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
		Name:      "target-allocator-service-acct",
		Namespace: testNamespace,
		Labels: map[string]string{
			"app.kubernetes.io/managed-by": "amazon-cloudwatch-agent-operator",
			"app.kubernetes.io/instance":   testNamespace + ".cloudwatch-agent",
			"app.kubernetes.io/part-of":    "amazon-cloudwatch-agent",
		},
	}}
	r := newTestReconciler(t, node, scraper, shared)

	reconcileTargetAllocator(t, r, node)
	reconcileTargetAllocator(t, r, scraper)
	settled := serviceAccountVersions(t, r.Client)
	require.Equal(t, []string{"cloudwatch-agent-cluster-scraper-target-allocator", "cloudwatch-agent-target-allocator"}, sortedKeys(settled))

	for i := 0; i < 3; i++ {
		reconcileTargetAllocator(t, r, node)
		reconcileTargetAllocator(t, r, scraper)
	}
	require.Equal(t, settled, serviceAccountVersions(t, r.Client), "a reconcile with no changes updated a Target Allocator ServiceAccount")

	for _, agent := range []*v1alpha1.AmazonCloudWatchAgent{node, scraper} {
		var deployment appsv1.Deployment
		require.NoError(t, r.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: agent.Name + "-target-allocator"}, &deployment))
		require.Equal(t, agent.Name+"-target-allocator", deployment.Spec.Template.Spec.ServiceAccountName)
	}
}

func TestTargetAllocatorServiceAccountNotCreatedWhenSet(t *testing.T) {
	agent := targetAllocatorAgent("cloudwatch-agent", "uid-node", "my-ta-sa")
	r := newTestReconciler(t, agent)

	reconcileTargetAllocator(t, r, agent)

	require.Empty(t, serviceAccountVersions(t, r.Client))
	var deployment appsv1.Deployment
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: "cloudwatch-agent-target-allocator"}, &deployment))
	require.Equal(t, "my-ta-sa", deployment.Spec.Template.Spec.ServiceAccountName)
	err := r.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: "target-allocator-service-acct"}, &corev1.ServiceAccount{})
	require.True(t, apierrors.IsNotFound(err), err)
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
