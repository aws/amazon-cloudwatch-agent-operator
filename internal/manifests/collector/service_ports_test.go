// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package collector

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/aws/amazon-cloudwatch-agent-operator/apis/v1alpha1"
	"github.com/aws/amazon-cloudwatch-agent-operator/internal/manifests"
)

func TestContainerPortsToServicePortListIsSortedByName(t *testing.T) {
	portMap := map[string]corev1.ContainerPort{
		"udp-port":  {Name: "udp-port", ContainerPort: 2000, Protocol: corev1.ProtocolUDP},
		"cwa-otlp":  {Name: "cwa-otlp", ContainerPort: 4317, Protocol: corev1.ProtocolTCP},
		"server":    {Name: "server", ContainerPort: 4311, Protocol: corev1.ProtocolTCP},
		"appsig-gr": {Name: "appsig-gr", ContainerPort: 4315, Protocol: corev1.ProtocolTCP},
		"emf":       {Name: "emf", ContainerPort: 25888, Protocol: corev1.ProtocolTCP},
		"http-port": {Name: "http-port", ContainerPort: 4318, Protocol: corev1.ProtocolTCP},
	}
	expected := []corev1.ServicePort{
		{Name: "appsig-gr", Port: 4315, Protocol: corev1.ProtocolTCP},
		{Name: "cwa-otlp", Port: 4317, Protocol: corev1.ProtocolTCP},
		{Name: "emf", Port: 25888, Protocol: corev1.ProtocolTCP},
		{Name: "http-port", Port: 4318, Protocol: corev1.ProtocolTCP},
		{Name: "server", Port: 4311, Protocol: corev1.ProtocolTCP},
		{Name: "udp-port", Port: 2000, Protocol: corev1.ProtocolUDP},
	}

	// Map iteration order is randomized, so repeat to make an unsorted result very likely to show up.
	for i := 0; i < 50; i++ {
		assert.Equal(t, expected, containerPortsToServicePortList(portMap))
	}
}

func TestServicePortOrderIsStable(t *testing.T) {
	params := manifests.Params{
		Log: logger,
		OtelCol: v1alpha1.AmazonCloudWatchAgent{
			ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "default"},
			Spec: v1alpha1.AmazonCloudWatchAgentSpec{
				Config: getStringFromFile("./test-resources/applicationSignalsXRayTracesCustom.json"),
			},
		},
	}

	first, err := Service(params)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Greater(t, len(first.Spec.Ports), 1)

	for i := 0; i < 50; i++ {
		next, err := Service(params)
		require.NoError(t, err)
		require.NotNil(t, next)
		assert.Equal(t, first.Spec.Ports, next.Spec.Ports)
	}
}
