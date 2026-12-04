package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestControllerManager(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("run make integration to start the test API server")
	}
	env := &envtest.Environment{UseExistingCluster: new(false)}
	rc, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if stopErr := env.Stop(); stopErr != nil {
			t.Error(stopErr)
		}
	})
	admin, err := client.New(rc, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	applyRBAC(t, admin)
	user, err := env.AddUser(envtest.User{
		Name: "system:serviceaccount:kube-system:kube-alert",
	}, rc)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := user.KubeConfig()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "kubeconfig")
	if err = os.WriteFile(path, credentials, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(dir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	probePort, metricsPort := freePorts(t)
	args := []string{"-k", path, "--leader-elect", "--leader-election-namespace=kube-system",
		"--healthcheck-port=" + probePort, "--metrics-port=" + metricsPort,
		"-d", "-m", "test"}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, args, out, os.Stderr) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(15 * time.Second):
			t.Error("manager did not shut down")
		}
	}()

	for _, path := range []string{"/health", "/readyz"} {
		await(t, func() bool { return strings.Contains(fetch(probePort, path), "ok") })
	}
	node := &core.Node{}
	node.Name = "worker"
	if err := admin.Create(ctx, node); err != nil {
		t.Fatal(err)
	}
	node.Status.Conditions = []core.NodeCondition{{
		Type: core.NodeReady, Status: core.ConditionFalse, Reason: "KubeletNotReady",
	}}
	if err := admin.Status().Update(ctx, node); err != nil {
		t.Fatal(err)
	}
	await(t, func() bool {
		data, err := os.ReadFile(out.Name())
		return err == nil && strings.Contains(string(data), "test Node failure: worker:") &&
			strings.Contains(string(data), "KubeletNotReady")
	})
	pod := &core.Pod{}
	pod.Namespace, pod.Name = "default", "example"
	pod.Spec.Containers = []core.Container{{Name: "app", Image: "example.invalid/app"}}
	if err := admin.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	await(t, func() bool {
		const sample = "controller_runtime_reconcile_total" +
			`{controller="pod",result="requeue_after"} 1`
		return strings.Contains(fetch(metricsPort, "/metrics"), sample)
	})
}

func applyRBAC(t *testing.T, c client.Client) {
	t.Helper()
	f, err := os.Open("deploy/rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := yaml.NewYAMLOrJSONDecoder(f, 4096)
	for {
		obj := &unstructured.Unstructured{}
		if err := d.Decode(obj); errors.Is(err, io.EOF) {
			return
		} else if err != nil {
			t.Fatal(err)
		}
		if err := c.Create(t.Context(), obj); err != nil {
			t.Fatal(err)
		}
	}
}

func freePorts(t *testing.T) (string, string) {
	t.Helper()
	var ports [2]string
	for i := range ports {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		ports[i] = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	}
	return ports[0], ports[1]
}

func await(t *testing.T, ready func() bool) {
	t.Helper()
	err := wait.PollUntilContextTimeout(t.Context(), 50*time.Millisecond, 30*time.Second,
		true, func(context.Context) (bool, error) { return ready(), nil })
	if err != nil {
		t.Fatal(err)
	}
}

func fetch(port, path string) string {
	c := http.Client{Timeout: time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + path)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}
