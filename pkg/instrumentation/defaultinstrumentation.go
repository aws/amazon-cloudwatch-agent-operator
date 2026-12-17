// Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package instrumentation

import (
	"errors"
	"fmt"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/aws/amazon-cloudwatch-agent-operator/apis/v1alpha1"
	"github.com/aws/amazon-cloudwatch-agent-operator/internal/manifests/collector/adapters"
	"github.com/aws/amazon-cloudwatch-agent-operator/pkg/instrumentation/jmx"
)

const (
	defaultAPIVersion      = "cloudwatch.aws.amazon.com/v1alpha1"
	defaultInstrumentation = "java-instrumentation"
	defaultNamespace       = "default"
	defaultKind            = "Instrumentation"

	http  = "http"
	https = "https"

	java    = "JAVA"
	python  = "PYTHON"
	dotNet  = "DOTNET"
	nodeJS  = "NODEJS"
	limit   = "LIMIT"
	request = "REQUEST"

	// k8sModeEKS is the operator's k8s-mode value indicating an EKS cluster (mirrors the
	// CloudWatch agent's KubernetesMode == ModeEKS); other modes (ROSA, native K8S) use the
	// generic "k8s:" Environment prefix.
	k8sModeEKS = "EKS"
)

func getInstrumentationConfigForResource(langStr string, resourceStr string) corev1.ResourceList {
	instrumentationConfigCpu, _ := os.LookupEnv("AUTO_INSTRUMENTATION_" + langStr + "_CPU_" + resourceStr)
	instrumentationConfigMemory, _ := os.LookupEnv("AUTO_INSTRUMENTATION_" + langStr + "_MEM_" + resourceStr)

	instrumentationConfigForResource := corev1.ResourceList{}
	instrumentationConfigCpuQuantity, err := resource.ParseQuantity(instrumentationConfigCpu)
	if err == nil {
		instrumentationConfigForResource[corev1.ResourceCPU] = instrumentationConfigCpuQuantity
	}
	instrumentationConfigMemoryQuantity, err := resource.ParseQuantity(instrumentationConfigMemory)
	if err == nil {
		instrumentationConfigForResource[corev1.ResourceMemory] = instrumentationConfigMemoryQuantity
	}
	return instrumentationConfigForResource
}

func getDefaultInstrumentation(agentConfig *adapters.CwaConfig, k8sMode string, additionalEnvs map[Type]map[string]string, isWindowsPod bool) (*v1alpha1.Instrumentation, error) {
	javaInstrumentationImage, ok := os.LookupEnv("AUTO_INSTRUMENTATION_JAVA")
	if !ok {
		return nil, errors.New("unable to determine java instrumentation image")
	}
	pythonInstrumentationImage, ok := os.LookupEnv("AUTO_INSTRUMENTATION_PYTHON")
	if !ok {
		return nil, errors.New("unable to determine python instrumentation image")
	}
	dotNetInstrumentationImage, ok := os.LookupEnv("AUTO_INSTRUMENTATION_DOTNET")
	if !ok {
		return nil, errors.New("unable to determine dotnet instrumentation image")
	}
	nodeJSInstrumentationImage, ok := os.LookupEnv("AUTO_INSTRUMENTATION_NODEJS")
	if !ok {
		return nil, errors.New("unable to determine nodejs instrumentation image")
	}

	cloudwatchAgentServiceEndpoint := "cloudwatch-agent.amazon-cloudwatch"
	if isWindowsPod {
		// Windows pods use the headless service endpoint due to limitations with the agent on host network mode
		// https://kubernetes.io/docs/concepts/services-networking/windows-networking/#limitations
		cloudwatchAgentServiceEndpoint = "cloudwatch-agent-windows-headless.amazon-cloudwatch.svc.cluster.local"
	}

	// set protocol by checking cloudwatch agent config for tls setting
	exporterPrefix := http
	isApplicationSignalsEnabled := agentConfig != nil && agentConfig.GetApplicationSignalsMetricsConfig() != nil

	if isApplicationSignalsEnabled {
		if agentConfig.GetApplicationSignalsMetricsConfig().TLS != nil {
			exporterPrefix = https
		}
	}

	// Inject the cluster name (and, on EKS, cloud.platform=aws_eks) into instrumented pods so
	// the SDK resolves the same Environment the CloudWatch agent does. The cluster name comes
	// from the agent config's application_signals.hosted_in (the SAME value the agent uses) —
	// the in-pod OTel EKS detector is RBAC-gated and the operator does not otherwise inject the
	// cluster name. The eks-vs-k8s prefix is driven by k8sMode, mirroring the agent's
	// KubernetesMode == ModeEKS ? "eks:" : "k8s:" logic (so AppSignals and
	// ServiceEvents/DynamicInstrumentation stay consistent). See EKS_OPERATOR_CHANGE.md.
	resourceAttributes := defaultResourceAttributes(agentConfig, k8sMode)

	return &v1alpha1.Instrumentation{
		Status: v1alpha1.InstrumentationStatus{},
		TypeMeta: metav1.TypeMeta{
			APIVersion: defaultAPIVersion,
			Kind:       defaultKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      defaultInstrumentation,
			Namespace: defaultNamespace,
		},
		Spec: v1alpha1.InstrumentationSpec{
			Propagators: []v1alpha1.Propagator{
				v1alpha1.TraceContext,
				v1alpha1.Baggage,
				v1alpha1.XRay,
			},
			Resource: v1alpha1.Resource{
				Attributes: resourceAttributes,
			},
			Java: v1alpha1.Java{
				Image: javaInstrumentationImage,
				Env:   getJavaEnvs(isApplicationSignalsEnabled, cloudwatchAgentServiceEndpoint, exporterPrefix, additionalEnvs[TypeJava]),
				Resources: corev1.ResourceRequirements{
					Limits:   getInstrumentationConfigForResource(java, limit),
					Requests: getInstrumentationConfigForResource(java, request),
				},
			},
			Python: v1alpha1.Python{
				Image: pythonInstrumentationImage,
				Env:   getPythonEnvs(isApplicationSignalsEnabled, cloudwatchAgentServiceEndpoint, exporterPrefix, additionalEnvs[TypePython]),
				Resources: corev1.ResourceRequirements{
					Limits:   getInstrumentationConfigForResource(python, limit),
					Requests: getInstrumentationConfigForResource(python, request),
				},
			},
			DotNet: v1alpha1.DotNet{
				Image: dotNetInstrumentationImage,
				Env:   getDotNetEnvs(isApplicationSignalsEnabled, cloudwatchAgentServiceEndpoint, exporterPrefix, additionalEnvs[TypeDotNet]),
				Resources: corev1.ResourceRequirements{
					Limits:   getInstrumentationConfigForResource(dotNet, limit),
					Requests: getInstrumentationConfigForResource(dotNet, request),
				},
			},
			NodeJS: v1alpha1.NodeJS{
				Image: nodeJSInstrumentationImage,
				Env:   getNodeJSEnvs(isApplicationSignalsEnabled, cloudwatchAgentServiceEndpoint, exporterPrefix, additionalEnvs[TypeDotNet]),
				Resources: corev1.ResourceRequirements{
					Limits:   getInstrumentationConfigForResource(nodeJS, limit),
					Requests: getInstrumentationConfigForResource(nodeJS, request),
				},
			},
		},
	}, nil
}

// defaultResourceAttributes builds the resource attributes the operator injects into every
// instrumented pod's default Instrumentation. It sets k8s.cluster.name (from the agent
// config's hosted_in) so the SDK can resolve the platform-scoped Environment, and on EKS
// also cloud.platform=aws_eks so the SDK yields the "eks:" prefix (vs the generic "k8s:" for
// ROSA / native K8s) — mirroring the agent's KubernetesMode-driven prefix. Returns nil when
// no cluster name is available (e.g. EC2/on-prem-no-cluster), leaving resolution unchanged.
func defaultResourceAttributes(agentConfig *adapters.CwaConfig, k8sMode string) map[string]string {
	if agentConfig == nil {
		return nil
	}
	clusterName := agentConfig.GetClusterName()
	if clusterName == "" {
		return nil
	}
	attrs := map[string]string{
		"k8s.cluster.name": clusterName,
	}
	// Only claim the EKS platform when the deployment is actually EKS; ROSA / native K8s must
	// keep the generic "k8s:" prefix, matching the agent (KubernetesMode == ModeEKS ? eks : k8s).
	if strings.EqualFold(k8sMode, k8sModeEKS) {
		attrs["cloud.platform"] = "aws_eks"
	}
	return attrs
}

// getSharedOtlpEndpointEnvs returns the OTLP logs/metrics endpoints routed to the CloudWatch Agent.
// Shared by Service Events and Dynamic Instrumentation
func getSharedOtlpEndpointEnvs(cloudwatchAgentServiceEndpoint, exporterPrefix string) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: "OTEL_AWS_OTLP_LOGS_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/logs", exporterPrefix, cloudwatchAgentServiceEndpoint)},
		{Name: "OTEL_AWS_OTLP_METRICS_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)},
	}
}

func getServiceEventsEnvs(langStr string) []corev1.EnvVar {
	var envs []corev1.EnvVar
	if enabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_" + langStr + "_SERVICE_EVENTS_ENABLED"); ok {
		envs = append(envs, corev1.EnvVar{Name: "OTEL_AWS_SERVICE_EVENTS_ENABLED", Value: enabled})
	}
	if functionInstrumentEnabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_" + langStr + "_SERVICE_EVENTS_FUNCTION_INSTRUMENT_ENABLED"); ok {
		envs = append(envs, corev1.EnvVar{Name: "OTEL_AWS_SERVICE_EVENTS_FUNCTION_INSTRUMENT_ENABLED", Value: functionInstrumentEnabled})
	}
	if profilerEnabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_" + langStr + "_SERVICE_EVENTS_PROFILER_ENABLED"); ok {
		envs = append(envs, corev1.EnvVar{Name: "OTEL_AWS_SERVICE_EVENTS_PROFILER_ENABLED", Value: profilerEnabled})
	}
	return envs
}

func getDynamicInstrumentationEnvs(langStr, cloudwatchAgentServiceEndpoint string) []corev1.EnvVar {
	envs := []corev1.EnvVar{
		{Name: "OTEL_AWS_DYNAMIC_INSTRUMENTATION_API_URL", Value: fmt.Sprintf("%s://%s:2000", http, cloudwatchAgentServiceEndpoint)},
	}
	if enabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_" + langStr + "_DYNAMIC_INSTRUMENTATION_ENABLED"); ok {
		envs = append(envs, corev1.EnvVar{Name: "OTEL_AWS_DYNAMIC_INSTRUMENTATION_ENABLED", Value: enabled})
	}
	return envs
}

func getJavaEnvs(isAppSignalsEnabled bool, cloudwatchAgentServiceEndpoint, exporterPrefix string, additionalEnvs map[string]string) []corev1.EnvVar {
	envs := []corev1.EnvVar{
		{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "http/protobuf"},
		{Name: "OTEL_METRICS_EXPORTER", Value: "none"},
		{Name: "OTEL_LOGS_EXPORTER", Value: "none"},
	}

	if isAppSignalsEnabled {
		isJavaRuntimeEnabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_JAVA_RUNTIME_ENABLED")
		if !ok {
			isJavaRuntimeEnabled = "true"
		}
		appSignalsEnvs := []corev1.EnvVar{
			{Name: "OTEL_AWS_APP_SIGNALS_ENABLED", Value: "true"}, //TODO: remove in favor of new name once safe
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_ENABLED", Value: "true"},
			{Name: "OTEL_TRACES_SAMPLER_ARG", Value: fmt.Sprintf("endpoint=%s://%s:2000", http, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_TRACES_SAMPLER", Value: "xray"},
			{Name: "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/traces", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_AWS_APP_SIGNALS_EXPORTER_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)}, //TODO: remove in favor of new name once safe
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_EXPORTER_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_RUNTIME_ENABLED", Value: isJavaRuntimeEnabled},
		}
		envs = append(envs, appSignalsEnvs...)
		envs = append(envs, getSharedOtlpEndpointEnvs(cloudwatchAgentServiceEndpoint, exporterPrefix)...)
		envs = append(envs, getServiceEventsEnvs(java)...)
		envs = append(envs, getDynamicInstrumentationEnvs(java, cloudwatchAgentServiceEndpoint)...)
	} else {
		envs = append(envs, corev1.EnvVar{
			Name: "OTEL_TRACES_EXPORTER", Value: "none",
		})
	}

	var jmxEnvs []corev1.EnvVar
	if targetSystems, ok := additionalEnvs[jmx.EnvTargetSystem]; ok {
		jmxEnvs = []corev1.EnvVar{
			{Name: "OTEL_AWS_JMX_EXPORTER_METRICS_ENDPOINT", Value: fmt.Sprintf("%s://%s:4314/v1/metrics", http, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_JMX_TARGET_SYSTEM", Value: targetSystems},
		}
	}
	if len(jmxEnvs) != 0 {
		envs = append(envs, jmxEnvs...)
	}
	return envs
}

func getPythonEnvs(isAppSignalsEnabled bool, cloudwatchAgentServiceEndpoint, exporterPrefix string, additionalEnvs map[string]string) []corev1.EnvVar {
	var envs []corev1.EnvVar
	if isAppSignalsEnabled {
		isPythonRuntimeEnabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_PYTHON_RUNTIME_ENABLED")
		if !ok {
			isPythonRuntimeEnabled = "true"
		}
		envs = []corev1.EnvVar{
			{Name: "OTEL_AWS_APP_SIGNALS_ENABLED", Value: "true"}, //TODO: remove in favor of new name once safe
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_ENABLED", Value: "true"},
			{Name: "OTEL_TRACES_SAMPLER_ARG", Value: fmt.Sprintf("endpoint=%s://%s:2000", http, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_TRACES_SAMPLER", Value: "xray"},
			{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "http/protobuf"},
			{Name: "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/traces", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_AWS_APP_SIGNALS_EXPORTER_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)}, //TODO: remove in favor of new name once safe
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_EXPORTER_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_RUNTIME_ENABLED", Value: isPythonRuntimeEnabled},
			{Name: "OTEL_METRICS_EXPORTER", Value: "none"},
			{Name: "OTEL_PYTHON_DISTRO", Value: "aws_distro"},
			{Name: "OTEL_PYTHON_CONFIGURATOR", Value: "aws_configurator"},
			{Name: "OTEL_LOGS_EXPORTER", Value: "none"},
		}
		envs = append(envs, getSharedOtlpEndpointEnvs(cloudwatchAgentServiceEndpoint, exporterPrefix)...)
		envs = append(envs, getServiceEventsEnvs(python)...)
		envs = append(envs, getDynamicInstrumentationEnvs(python, cloudwatchAgentServiceEndpoint)...)
	}
	return envs
}

func getDotNetEnvs(isAppSignalsEnabled bool, cloudwatchAgentServiceEndpoint, exporterPrefix string, additionalEnvs map[string]string) []corev1.EnvVar {
	var envs []corev1.EnvVar
	if isAppSignalsEnabled {
		isDotNetRuntimeEnabled, ok := os.LookupEnv("AUTO_INSTRUMENTATION_DOTNET_RUNTIME_ENABLED")
		if !ok {
			isDotNetRuntimeEnabled = "true"
		}
		envs = []corev1.EnvVar{
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_ENABLED", Value: "true"},
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_RUNTIME_ENABLED", Value: isDotNetRuntimeEnabled},
			{Name: "OTEL_TRACES_SAMPLER_ARG", Value: fmt.Sprintf("endpoint=%s://%s:2000", http, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_TRACES_SAMPLER", Value: "xray"},
			{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "http/protobuf"},
			{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/traces", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_EXPORTER_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_METRICS_EXPORTER", Value: "none"},
			{Name: "OTEL_DOTNET_DISTRO", Value: "aws_distro"},
			{Name: "OTEL_DOTNET_CONFIGURATOR", Value: "aws_configurator"},
			{Name: "OTEL_LOGS_EXPORTER", Value: "none"},
			{Name: "OTEL_DOTNET_AUTO_PLUGINS", Value: "AWS.Distro.OpenTelemetry.AutoInstrumentation.Plugin, AWS.Distro.OpenTelemetry.AutoInstrumentation"},
		}
		envs = append(envs, getSharedOtlpEndpointEnvs(cloudwatchAgentServiceEndpoint, exporterPrefix)...)
		envs = append(envs, getServiceEventsEnvs(dotNet)...)
		envs = append(envs, getDynamicInstrumentationEnvs(dotNet, cloudwatchAgentServiceEndpoint)...)
	}
	return envs
}

func getNodeJSEnvs(isAppSignalsEnabled bool, cloudwatchAgentServiceEndpoint, exporterPrefix string, additionalEnvs map[string]string) []corev1.EnvVar {
	var envs []corev1.EnvVar
	if isAppSignalsEnabled {
		envs = []corev1.EnvVar{
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_ENABLED", Value: "true"},
			{Name: "OTEL_TRACES_SAMPLER_ARG", Value: fmt.Sprintf("endpoint=%s://%s:2000", http, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_TRACES_SAMPLER", Value: "xray"},
			{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "http/protobuf"},
			{Name: "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/traces", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_AWS_APPLICATION_SIGNALS_EXPORTER_ENDPOINT", Value: fmt.Sprintf("%s://%s:4316/v1/metrics", exporterPrefix, cloudwatchAgentServiceEndpoint)},
			{Name: "OTEL_METRICS_EXPORTER", Value: "none"},
			{Name: "OTEL_LOGS_EXPORTER", Value: "none"},
		}
		envs = append(envs, getSharedOtlpEndpointEnvs(cloudwatchAgentServiceEndpoint, exporterPrefix)...)
		envs = append(envs, getServiceEventsEnvs(nodeJS)...)
		envs = append(envs, getDynamicInstrumentationEnvs(nodeJS, cloudwatchAgentServiceEndpoint)...)
	}
	return envs
}
