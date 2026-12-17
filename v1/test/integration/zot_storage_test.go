package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	kindconfig "sigs.k8s.io/kind/pkg/apis/config/v1alpha4"
	"sigs.k8s.io/kind/pkg/cluster"

	"github.com/catalystcommunity/foundry/v1/internal/component/zot"
)

// TestZotRegistrySurvivesRestart runs Zot the way Foundry's systemd unit does,
// pushes an image, then removes and recreates the container as a service
// restart would. The image must still be served, and a Kubernetes node must
// be able to pull it.
//
// Before the fix, Zot stored images at the host path inside the container,
// which is not mounted, so removing the container deleted every image.
//
// Needs docker or podman (set ZOT_TEST_RUNTIME to choose). Kind follows
// KIND_EXPERIMENTAL_PROVIDER.
func TestZotRegistrySurvivesRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	runtime := os.Getenv("ZOT_TEST_RUNTIME")
	if runtime == "" {
		runtime = "docker"
	}
	runtimePath, err := exec.LookPath(runtime)
	if err != nil {
		t.Skipf("%s not found: %v", runtime, err)
	}

	ctx := context.Background()
	port := freePort(t)
	hostDir := t.TempDir()
	configDir := t.TempDir()

	cfg := zot.DefaultConfig()
	cfg.Version = "v2.1.8"
	cfg.Port = int64(port)
	cfg.DataDir = hostDir
	cfg.ConfigDir = configDir
	cfg.PullThroughCache = false

	configJSON, err := zot.GenerateConfig(cfg, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "config.json"), []byte(configJSON), 0o644))

	// The unit's ExecStart has no quoting, so splitting on spaces is exact.
	run := strings.Fields(zot.RunCommand(runtimePath, cfg))
	removeZot := func() { _ = exec.Command(runtimePath, "rm", "-f", "foundry-zot").Run() }
	startZot := func() {
		removeZot()
		// Like systemd, keep the runtime in the foreground for the container's life.
		cmd := exec.Command(run[0], run[1:]...)
		require.NoError(t, cmd.Start())
		go func() { _ = cmd.Wait() }()
		waitForRegistry(t, port)
	}
	t.Cleanup(removeZot)

	startZot()

	const repo = "foundry-test/busybox"
	const tag = "zot-restart"
	src := "docker.io/library/busybox:1.37"
	dst := fmt.Sprintf("localhost:%d/%s:%s", port, repo, tag)
	mustRun(t, runtimePath, "pull", "-q", src)
	mustRun(t, runtimePath, "tag", src, dst)
	pushArgs := []string{"push", dst}
	if strings.Contains(filepath.Base(runtimePath), "podman") {
		pushArgs = []string{"push", "--tls-verify=false", dst}
	}
	mustRun(t, runtimePath, pushArgs...)
	require.Contains(t, catalog(t, port), repo)

	// A systemd restart: ExecStopPost removes the container, ExecStart runs a new one.
	startZot()

	require.Contains(t, catalog(t, port), repo, "image was lost when the container was removed")
	entries, err := os.ReadDir(hostDir)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "Zot did not write to the host data directory")

	t.Run("kubernetes pulls the image after the restart", func(t *testing.T) {
		pullFromKind(ctx, t, runtimePath, port, fmt.Sprintf("zot.test:%d/%s:%s", port, repo, tag))
	})
}

// pullFromKind creates a kind cluster whose containerd reaches the registry on
// the container host, then runs a pod from image.
func pullFromKind(ctx context.Context, t *testing.T, runtimePath string, port int, image string) {
	t.Helper()
	name := fmt.Sprintf("foundry-zot-%d", time.Now().Unix())
	provider := newKindProvider()
	require.NoError(t, provider.Create(name,
		cluster.CreateWithV1Alpha4Config(&kindconfig.Cluster{
			TypeMeta: kindconfig.TypeMeta{APIVersion: "kind.x-k8s.io/v1alpha4", Kind: "Cluster"},
			Nodes:    []kindconfig.Node{{Role: kindconfig.ControlPlaneRole}},
			// Let containerd read per-registry settings from certs.d.
			ContainerdConfigPatches: []string{
				"[plugins.\"io.containerd.grpc.v1.cri\".registry]\n  config_path = \"/etc/containerd/certs.d\"",
			},
		}),
		cluster.CreateWithWaitForReady(5*time.Minute),
	))
	t.Cleanup(func() { _ = provider.Delete(name, "") })

	// containerd reads certs.d on each pull, so no restart is needed.
	node := name + "-control-plane"
	registryHost := fmt.Sprintf("zot.test:%d", port)
	hostsToml := fmt.Sprintf("server = \"http://host.containers.internal:%d\"\n\n[host.\"http://host.containers.internal:%d\"]\n  capabilities = [\"pull\", \"resolve\"]\n", port, port)
	if !strings.Contains(filepath.Base(runtimePath), "podman") {
		hostsToml = strings.ReplaceAll(hostsToml, "host.containers.internal", "host.docker.internal")
	}
	dir := "/etc/containerd/certs.d/" + registryHost
	mustRun(t, runtimePath, "exec", node, "mkdir", "-p", dir)
	write := exec.Command(runtimePath, "exec", "-i", node, "tee", dir+"/hosts.toml")
	write.Stdin = strings.NewReader(hostsToml)
	out, err := write.CombinedOutput()
	require.NoError(t, err, string(out))

	kubeconfig, err := provider.KubeConfig(name, false)
	require.NoError(t, err)
	restCfg, err := clientcmd.RESTConfigFromKubeConfig([]byte(kubeconfig))
	require.NoError(t, err)
	client, err := kubernetes.NewForConfig(restCfg)
	require.NoError(t, err)

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "zot-pull"},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers:    []corev1.Container{{Name: "c", Image: image, Command: []string{"true"}}},
		},
	}
	_, err = client.CoreV1().Pods("default").Create(ctx, pod, metav1.CreateOptions{})
	require.NoError(t, err)

	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		p, err := client.CoreV1().Pods("default").Get(ctx, "zot-pull", metav1.GetOptions{})
		require.NoError(t, err)
		if p.Status.Phase == corev1.PodSucceeded {
			return
		}
		for _, cs := range p.Status.ContainerStatuses {
			if w := cs.State.Waiting; w != nil && (w.Reason == "ErrImagePull" || w.Reason == "ImagePullBackOff") {
				t.Fatalf("kind could not pull %s: %s", image, w.Message)
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("pod using %s did not complete", image)
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func waitForRegistry(t *testing.T, port int) {
	t.Helper()
	url := fmt.Sprintf("http://localhost:%d/v2/", port)
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(url); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("Zot did not answer on %s", url)
}

func catalog(t *testing.T, port int) []string {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("http://localhost:%d/v2/_catalog", port))
	require.NoError(t, err)
	defer resp.Body.Close()
	var body struct {
		Repositories []string `json:"repositories"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	return body.Repositories
}

func mustRun(t *testing.T, name string, args ...string) {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	require.NoError(t, err, "%s %s: %s", name, strings.Join(args, " "), out)
}
