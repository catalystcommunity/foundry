package contour

import (
	"context"
	"testing"

	"github.com/catalystcommunity/foundry/v1/internal/component"
	"github.com/catalystcommunity/foundry/v1/internal/helm"
	"github.com/catalystcommunity/foundry/v1/internal/k8s"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

func TestDefaultConfig_EnvoyTimeouts(t *testing.T) {
	cfg := DefaultConfig()
	require.NotNil(t, cfg.EnvoyTimeouts)
	assert.Equal(t, strPtr("300s"), cfg.EnvoyTimeouts.ConnectionIdle)
	assert.Equal(t, strPtr("300s"), cfg.EnvoyTimeouts.StreamIdle)
	assert.Nil(t, cfg.EnvoyTimeouts.Request, "request timeout must not be set globally by default")
	assert.Nil(t, cfg.EnvoyTimeouts.MaxConnectionDuration)
	assert.Nil(t, cfg.EnvoyTimeouts.DelayedClose)
	assert.Nil(t, cfg.EnvoyTimeouts.ConnectionShutdownGracePeriod)
	assert.Nil(t, cfg.EnvoyTimeouts.Connect)
}

func TestParseConfig_EnvoyTimeouts(t *testing.T) {
	tests := []struct {
		name  string
		input map[string]interface{}
		check func(t *testing.T, got *ContourEnvoyTimeouts)
	}{
		{
			name:  "seconds as integer above 99999",
			input: map[string]interface{}{"stream_idle": 250000},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("250000s"), got.StreamIdle)
				assert.Equal(t, strPtr("300s"), got.ConnectionIdle, "unset keys keep the Foundry default")
			},
		},
		{
			name:  "seconds as float from JSON",
			input: map[string]interface{}{"connection_idle": float64(900)},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("900s"), got.ConnectionIdle)
			},
		},
		{
			name:  "seconds as numeric string",
			input: map[string]interface{}{"connection_idle": "900"},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("900s"), got.ConnectionIdle)
			},
		},
		{
			name:  "duration string with seconds above 99999",
			input: map[string]interface{}{"max_connection_duration": "123456s"},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("123456s"), got.MaxConnectionDuration)
			},
		},
		{
			name:  "hours",
			input: map[string]interface{}{"stream_idle": "2h", "max_connection_duration": "1h30m"},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("2h"), got.StreamIdle)
				assert.Equal(t, strPtr("1h30m"), got.MaxConnectionDuration)
			},
		},
		{
			name:  "infinity",
			input: map[string]interface{}{"stream_idle": "infinity", "request": "Infinite"},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("infinity"), got.StreamIdle)
				assert.Equal(t, strPtr("infinity"), got.Request)
			},
		},
		{
			name:  "zero maps to infinity",
			input: map[string]interface{}{"stream_idle": 0, "connection_idle": "0s"},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("infinity"), got.StreamIdle)
				assert.Equal(t, strPtr("infinity"), got.ConnectionIdle)
			},
		},
		{
			name:  "null and empty remove the default",
			input: map[string]interface{}{"stream_idle": nil, "connection_idle": ""},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Nil(t, got.StreamIdle)
				assert.Nil(t, got.ConnectionIdle)
			},
		},
		{
			name: "all keys",
			input: map[string]interface{}{
				"connection_idle":                  "300s",
				"stream_idle":                      "900s",
				"request":                          "30s",
				"max_connection_duration":          "24h",
				"delayed_close":                    "1s",
				"connection_shutdown_grace_period": "10s",
				"connect":                          "5s",
			},
			check: func(t *testing.T, got *ContourEnvoyTimeouts) {
				assert.Equal(t, strPtr("30s"), got.Request)
				assert.Equal(t, strPtr("24h"), got.MaxConnectionDuration)
				assert.Equal(t, strPtr("1s"), got.DelayedClose)
				assert.Equal(t, strPtr("10s"), got.ConnectionShutdownGracePeriod)
				assert.Equal(t, strPtr("5s"), got.Connect)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseConfig(component.ComponentConfig{"envoy_timeouts": tt.input})
			require.NoError(t, err)
			require.NotNil(t, cfg.EnvoyTimeouts)
			tt.check(t, cfg.EnvoyTimeouts)
		})
	}
}

func TestParseConfig_EnvoyTimeoutsErrors(t *testing.T) {
	tests := []struct {
		name    string
		raw     interface{}
		wantErr string
	}{
		{"bad string", map[string]interface{}{"stream_idle": "five minutes"}, "envoy_timeouts.stream_idle: invalid duration \"five minutes\""},
		{"negative seconds", map[string]interface{}{"stream_idle": -5}, "must not be negative"},
		{"negative duration", map[string]interface{}{"connection_idle": "-5s"}, "must not be negative"},
		{"too large", map[string]interface{}{"stream_idle": 1e12}, "too large"},
		{"overflow string", map[string]interface{}{"stream_idle": "9999999999h"}, "invalid duration"},
		{"wrong type", map[string]interface{}{"stream_idle": true}, "invalid duration true"},
		{"unknown key", map[string]interface{}{"stream_idel": "300s"}, "envoy_timeouts.stream_idel: unknown key"},
		{"not a map", "300s", "envoy_timeouts must be a map"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseConfig(component.ComponentConfig{"envoy_timeouts": tt.raw})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestParseConfig_NoEnvoyTimeoutsKeepsDefaults(t *testing.T) {
	cfg, err := ParseConfig(component.ComponentConfig{})
	require.NoError(t, err)
	assert.Equal(t, DefaultEnvoyTimeouts(), cfg.EnvoyTimeouts)
}

func TestGenerateContourConfigurationManifest_Timeouts(t *testing.T) {
	timeouts := &ContourEnvoyTimeouts{
		ConnectionIdle: strPtr("300s"),
		StreamIdle:     strPtr("infinity"),
		Request:        strPtr("2h"),
	}
	manifest := generateContourConfigurationManifest("projectcontour", timeouts)

	var doc map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(manifest), &doc))
	spec := doc["spec"].(map[string]interface{})
	assert.Contains(t, spec, "gateway")
	envoy := spec["envoy"].(map[string]interface{})
	got := envoy["timeouts"].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{
		"connectionIdleTimeout": "300s",
		"streamIdleTimeout":     "infinity",
		"requestTimeout":        "2h",
	}, got, "only set timeouts are written")
}

func TestGenerateContourConfigurationManifest_NoTimeouts(t *testing.T) {
	for _, timeouts := range []*ContourEnvoyTimeouts{nil, {}} {
		manifest := generateContourConfigurationManifest("projectcontour", timeouts)
		assert.NotContains(t, manifest, "envoy:")
		assert.NotContains(t, manifest, "timeouts:")

		var doc map[string]interface{}
		require.NoError(t, yaml.Unmarshal([]byte(manifest), &doc))
	}
}

func TestInstall_AppliesEnvoyTimeoutsOnUpgradeAndGatewayResources(t *testing.T) {
	helmClient := &mockHelmClient{
		listReleases: []helm.Release{
			{Name: "contour", Namespace: "projectcontour", Status: "deployed"},
		},
	}
	k8sClient := &mockK8sClient{
		pods:                    []*k8s.Pod{{Name: "contour-1", Namespace: "projectcontour", Status: "Running"}},
		serviceMonitorCRDExists: true,
		crdExists:               map[string]bool{},
	}

	cfg, err := ParseConfig(component.ComponentConfig{
		"envoy_timeouts": map[string]interface{}{"stream_idle": "900s", "connection_idle": 900},
	})
	require.NoError(t, err)
	require.NoError(t, Install(context.Background(), helmClient, k8sClient, cfg))

	// Upgrade path (before Helm) and createGatewayResources both apply it.
	require.Len(t, k8sClient.appliedManifests, 4)
	for _, i := range []int{0, 2} {
		assert.Contains(t, k8sClient.appliedManifests[i], "kind: ContourConfiguration")
		assert.Contains(t, k8sClient.appliedManifests[i], `streamIdleTimeout: "900s"`)
		assert.Contains(t, k8sClient.appliedManifests[i], `connectionIdleTimeout: "900s"`)
		assert.NotContains(t, k8sClient.appliedManifests[i], "requestTimeout")
	}
}

func TestInstall_InvalidEnvoyTimeoutFailsBeforeClusterWrites(t *testing.T) {
	helmClient := &mockHelmClient{}
	k8sClient := &mockK8sClient{serviceMonitorCRDExists: true}

	cfg := DefaultConfig()
	cfg.EnvoyTimeouts.StreamIdle = strPtr("soon")
	err := Install(context.Background(), helmClient, k8sClient, cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "envoy_timeouts.stream_idle")
	assert.Empty(t, k8sClient.appliedManifests)
	assert.Empty(t, helmClient.chartsInstalled)
}

func TestBuildHelmValues_ContourConfigHashRollsController(t *testing.T) {
	cfg := DefaultConfig()
	annotations := func(c *Config) map[string]interface{} {
		contour := buildHelmValues(c)["contour"].(map[string]interface{})
		a, ok := contour["podAnnotations"].(map[string]interface{})
		require.True(t, ok, "podAnnotations must be set when the Gateway is created")
		return a
	}

	base := annotations(cfg)[ContourConfigHashAnnotation]
	require.NotEmpty(t, base)
	assert.Equal(t, base, annotations(DefaultConfig())[ContourConfigHashAnnotation], "hash must be stable")

	changed := DefaultConfig()
	changed.EnvoyTimeouts.StreamIdle = strPtr("900s")
	assert.NotEqual(t, base, annotations(changed)[ContourConfigHashAnnotation], "a timeout change must change the hash")

	noGateway := DefaultConfig()
	noGateway.CreateGateway = false
	contour := buildHelmValues(noGateway)["contour"].(map[string]interface{})
	assert.NotContains(t, contour, "podAnnotations")
}
