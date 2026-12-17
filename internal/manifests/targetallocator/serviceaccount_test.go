// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package targetallocator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/aws/amazon-cloudwatch-agent-operator/apis/v1alpha1"
	"github.com/aws/amazon-cloudwatch-agent-operator/internal/manifests"
)

func TestServiceAccountNewDefault(t *testing.T) {
	// prepare
	otelcol := v1alpha1.AmazonCloudWatchAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name: "my-instance",
		},
	}

	// test
	sa := ServiceAccountName(otelcol)

	// verify
	assert.Equal(t, "my-instance-target-allocator", sa)
}

func TestServiceAccountOverride(t *testing.T) {
	// prepare
	otelcol := v1alpha1.AmazonCloudWatchAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name: "my-instance",
		},
		Spec: v1alpha1.AmazonCloudWatchAgentSpec{
			TargetAllocator: v1alpha1.AmazonCloudWatchAgentTargetAllocator{
				ServiceAccount: "my-special-sa",
			},
		},
	}

	// test
	sa := ServiceAccountName(otelcol)

	// verify
	assert.Equal(t, "my-special-sa", sa)
}

func TestServiceAccountIsPerInstance(t *testing.T) {
	newParams := func(name string) manifests.Params {
		return manifests.Params{OtelCol: v1alpha1.AmazonCloudWatchAgent{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "amazon-cloudwatch"},
		}}
	}

	node := ServiceAccount(newParams("cloudwatch-agent"))
	scraper := ServiceAccount(newParams("cloudwatch-agent-cluster-scraper"))

	assert.Equal(t, "cloudwatch-agent-target-allocator", node.Name)
	assert.Equal(t, "cloudwatch-agent-cluster-scraper-target-allocator", scraper.Name)
	assert.Equal(t, "amazon-cloudwatch.cloudwatch-agent", node.Labels["app.kubernetes.io/instance"])
	assert.Equal(t, "amazon-cloudwatch.cloudwatch-agent-cluster-scraper", scraper.Labels["app.kubernetes.io/instance"])
	assert.Equal(t, node.Name, ServiceAccountName(newParams("cloudwatch-agent").OtelCol))
}

func TestServiceAccountNotCreatedWhenSet(t *testing.T) {
	params := manifests.Params{OtelCol: v1alpha1.AmazonCloudWatchAgent{
		ObjectMeta: metav1.ObjectMeta{Name: "my-instance"},
		Spec: v1alpha1.AmazonCloudWatchAgentSpec{
			TargetAllocator: v1alpha1.AmazonCloudWatchAgentTargetAllocator{ServiceAccount: "my-special-sa"},
		},
	}}

	assert.Nil(t, ServiceAccount(params))
}
