package integration

import (
	"os"

	"sigs.k8s.io/kind/pkg/cluster"
)

// newKindProvider returns a Kind provider, honoring KIND_EXPERIMENTAL_PROVIDER
// the way the kind CLI does. The library ignores it, so on a host whose docker
// command is really podman it would otherwise detect the wrong runtime.
func newKindProvider() *cluster.Provider {
	if os.Getenv("KIND_EXPERIMENTAL_PROVIDER") == "podman" {
		return cluster.NewProvider(cluster.ProviderWithPodman())
	}
	return cluster.NewProvider()
}
