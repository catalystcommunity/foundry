package zot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateConfig_Defaults(t *testing.T) {
	cfg := DefaultConfig()

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)
	require.NotEmpty(t, configStr)

	// Parse the JSON to validate structure
	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Verify basic structure
	assert.Equal(t, "1.1.0", zotConfig.DistSpecVersion)
	assert.Equal(t, containerDataDir, zotConfig.Storage.RootDirectory)
	assert.True(t, zotConfig.Storage.GC)
	assert.True(t, zotConfig.Storage.Dedupe)
	assert.Equal(t, "0.0.0.0", zotConfig.HTTP.Address)
	assert.Equal(t, "5000", zotConfig.HTTP.Port)
	assert.Equal(t, "info", zotConfig.Log.Level)
	assert.Equal(t, "/dev/stdout", zotConfig.Log.Output)
}

func TestGenerateConfig_WithPullThroughCache(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PullThroughCache = true

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Verify extensions are present
	require.NotNil(t, zotConfig.Extensions)
	require.NotNil(t, zotConfig.Extensions.Sync)
	assert.True(t, zotConfig.Extensions.Sync.Enable)

	// Verify registries (Docker Hub and GHCR)
	require.Len(t, zotConfig.Extensions.Sync.Registries, 2)

	// Docker Hub registry
	dockerRegistry := zotConfig.Extensions.Sync.Registries[0]
	assert.Equal(t, []string{"https://registry-1.docker.io"}, dockerRegistry.URLs)
	assert.True(t, dockerRegistry.TLSVerify)
	assert.True(t, dockerRegistry.OnDemand)

	// GHCR registry
	ghcrRegistry := zotConfig.Extensions.Sync.Registries[1]
	assert.Equal(t, []string{"https://ghcr.io"}, ghcrRegistry.URLs)
	assert.True(t, ghcrRegistry.TLSVerify)
	assert.True(t, ghcrRegistry.OnDemand)

	// Verify search and UI are enabled
	require.NotNil(t, zotConfig.Extensions.Search)
	assert.True(t, zotConfig.Extensions.Search.Enable)
	require.NotNil(t, zotConfig.Extensions.UI)
	assert.True(t, zotConfig.Extensions.UI.Enable)

	// Verify metrics are always enabled
	require.NotNil(t, zotConfig.Extensions.Metrics)
	assert.True(t, zotConfig.Extensions.Metrics.Enable)
	require.NotNil(t, zotConfig.Extensions.Metrics.Prometheus)
	assert.Equal(t, "/metrics", zotConfig.Extensions.Metrics.Prometheus.Path)
}

func TestGenerateConfig_WithoutPullThroughCache(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PullThroughCache = false

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Extensions should still contain metrics (always enabled for Prometheus)
	// but Sync, Search, and UI should be nil when pull-through cache is disabled
	require.NotNil(t, zotConfig.Extensions)
	require.NotNil(t, zotConfig.Extensions.Metrics)
	assert.True(t, zotConfig.Extensions.Metrics.Enable)
	require.NotNil(t, zotConfig.Extensions.Metrics.Prometheus)
	assert.Equal(t, "/metrics", zotConfig.Extensions.Metrics.Prometheus.Path)
	assert.Nil(t, zotConfig.Extensions.Sync)
	assert.Nil(t, zotConfig.Extensions.Search)
	assert.Nil(t, zotConfig.Extensions.UI)
}

func TestGenerateConfig_CustomPort(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Port = 5050

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	assert.Equal(t, "5050", zotConfig.HTTP.Port)
}

func TestGenerateConfig_CustomDataDir(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DataDir = "/custom/data/path"

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// The host directory is mounted into the container; Zot must write to the
	// mount, never to the host path inside the container.
	assert.Equal(t, "/var/lib/zot", zotConfig.Storage.RootDirectory)
	assert.NotContains(t, configStr, "/custom/data/path")
}

// Regression: Zot was told to store images at the host path, which inside the
// container is not mounted, so every restart deleted all images.
func TestRegistryStorageSurvivesContainerRemoval(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     *Config
		hostDir string
	}{
		{"default data dir", DefaultConfig(), "/var/lib/foundry-zot"},
		{"storage mount path", &Config{Version: "latest", DataDir: "/var/lib/foundry-zot", ConfigDir: "/etc/foundry-zot", Port: 5000,
			StorageBackend: &StorageConfig{Type: "nfs", MountPath: "/mnt/nfs/zot"}}, "/mnt/nfs/zot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configStr, err := GenerateConfig(tc.cfg, nil)
			require.NoError(t, err)
			var zotConfig ZotConfig
			require.NoError(t, json.Unmarshal([]byte(configStr), &zotConfig))

			run := RunCommand("/usr/bin/docker", tc.cfg)
			assert.Contains(t, run, "-v "+tc.hostDir+":"+zotConfig.Storage.RootDirectory+" ",
				"Zot's rootDirectory must be the mount target of the host data directory")
		})
	}
}

func TestHostDataDir(t *testing.T) {
	for _, tc := range []struct {
		name    string
		storage *StorageConfig
		want    string
	}{
		{"no storage backend", nil, "/data"},
		{"backend without mount path", &StorageConfig{Type: "local"}, "/data"},
		{"mount path wins", &StorageConfig{Type: "nfs", MountPath: "/mnt/zot"}, "/mnt/zot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{DataDir: "/data", StorageBackend: tc.storage}
			assert.Equal(t, tc.want, cfg.HostDataDir())
		})
	}
}

func TestRunCommand(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "v2.1.0"
	cfg.Port = 5050

	run := RunCommand("/usr/bin/docker", cfg)

	assert.True(t, strings.HasPrefix(run, "/usr/bin/docker run --name foundry-zot "), run)
	assert.Contains(t, run, "-p 5050:5050 ")
	assert.Contains(t, run, "-v /var/lib/foundry-zot:"+containerDataDir+" ")
	assert.Contains(t, run, "-v /etc/foundry-zot/config.json:/etc/zot/config.json ")
	assert.True(t, strings.HasSuffix(run, " ghcr.io/project-zot/zot:v2.1.0"), run)
}

func TestGenerateConfig_WithBasicAuth(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Auth = &AuthConfig{
		Type: "basic",
		Config: map[string]interface{}{
			"htpasswd_path": "/etc/zot/htpasswd",
		},
	}

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Verify auth is configured
	require.NotNil(t, zotConfig.HTTP.Auth)
	assert.Equal(t, "/etc/zot/htpasswd", zotConfig.HTTP.Auth.HTPasswd.Path)
}

func TestGenerateConfig_WithUnknownAuth(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Auth = &AuthConfig{
		Type: "unknown",
		Config: map[string]interface{}{
			"some_key": "some_value",
		},
	}

	// Should not error, just ignore unknown auth type
	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Auth should be nil for unknown type
	assert.Nil(t, zotConfig.HTTP.Auth)
}

func TestGenerateConfig_ValidJSON(t *testing.T) {
	cfg := &Config{
		Version:          "v2.0.0",
		DataDir:          "/custom/data",
		ConfigDir:        "/custom/config",
		Port:             5050,
		PullThroughCache: true,
		Auth: &AuthConfig{
			Type: "basic",
			Config: map[string]interface{}{
				"htpasswd_path": "/etc/zot/htpasswd",
			},
		},
	}

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	// Should be valid JSON
	var result map[string]interface{}
	err = json.Unmarshal([]byte(configStr), &result)
	require.NoError(t, err)

	// Should be pretty-printed (contains newlines and indentation)
	assert.Contains(t, configStr, "\n")
	assert.Contains(t, configStr, "  ")
}

func TestGenerateConfig_CompleteConfiguration(t *testing.T) {
	cfg := &Config{
		Version:          "v2.0.0",
		DataDir:          "/var/lib/zot",
		ConfigDir:        "/etc/zot",
		Port:             5000,
		PullThroughCache: true,
		StorageBackend: &StorageConfig{
			Type:      "nfs",
			MountPath: "/mnt/nfs/zot",
		},
		Auth: &AuthConfig{
			Type: "basic",
			Config: map[string]interface{}{
				"htpasswd_path": "/etc/zot/htpasswd",
			},
		},
	}

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Verify all major sections
	assert.Equal(t, "1.1.0", zotConfig.DistSpecVersion)
	assert.Equal(t, "/var/lib/zot", zotConfig.Storage.RootDirectory)
	assert.Equal(t, "5000", zotConfig.HTTP.Port)
	assert.NotNil(t, zotConfig.Extensions)
	assert.NotNil(t, zotConfig.Extensions.Sync)
	assert.NotNil(t, zotConfig.HTTP.Auth)
}

func TestGenerateConfig_WithDockerHubCredentials(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PullThroughCache = true

	creds := &UpstreamRegistryCredentials{
		DockerHubUsername: "testuser",
		DockerHubPassword: "testpass",
	}

	configStr, err := GenerateConfig(cfg, creds)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Verify Docker Hub registry has credentials
	require.NotNil(t, zotConfig.Extensions)
	require.NotNil(t, zotConfig.Extensions.Sync)
	require.Len(t, zotConfig.Extensions.Sync.Registries, 2)

	dockerRegistry := zotConfig.Extensions.Sync.Registries[0]
	require.NotNil(t, dockerRegistry.Credentials)
	assert.Equal(t, "testuser", dockerRegistry.Credentials.Username)
	assert.Equal(t, "testpass", dockerRegistry.Credentials.Password)

	// GHCR should not have credentials
	ghcrRegistry := zotConfig.Extensions.Sync.Registries[1]
	assert.Nil(t, ghcrRegistry.Credentials)
}

func TestGenerateConfig_WithoutDockerHubCredentials(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PullThroughCache = true

	configStr, err := GenerateConfig(cfg, nil)
	require.NoError(t, err)

	var zotConfig ZotConfig
	err = json.Unmarshal([]byte(configStr), &zotConfig)
	require.NoError(t, err)

	// Docker Hub registry should not have credentials
	require.NotNil(t, zotConfig.Extensions)
	require.NotNil(t, zotConfig.Extensions.Sync)
	require.Len(t, zotConfig.Extensions.Sync.Registries, 2)

	dockerRegistry := zotConfig.Extensions.Sync.Registries[0]
	assert.Nil(t, dockerRegistry.Credentials)
}
