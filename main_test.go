package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bpineau/kube-alert/internal/config"
)

func TestCommand(t *testing.T) {
	var out, logs bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, &out, &logs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String()+out.String(), "Usage: kube-alert") {
		t.Fatal("missing usage")
	}
	for _, args := range [][]string{
		{"--typo"},
		{"-k", filepath.Join(t.TempDir(), "missing.yaml")},
		{"--log-output=syslog", "--log-server=missing-port"},
	} {
		if err := run(t.Context(), args, &out, &logs); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestKubeconfigPathsAndServerOverride(t *testing.T) {
	dir := t.TempDir()
	cluster := filepath.Join(dir, "cluster")
	contexts := filepath.Join(dir, "contexts")
	for path, document := range map[string]string{
		cluster: "clusters:\n- name: staging\n  cluster:\n" +
			"    server: https://example.invalid",
		contexts: "current-context: test\ncontexts:\n- name: test\n" +
			"  context:\n    cluster: staging",
	} {
		data := "apiVersion: v1\nkind: Config\n" + document + "\n"
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KUBECONFIG", cluster+string(os.PathListSeparator)+contexts)
	cfg, err := config.Parse(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"https://example.invalid", "https://override.invalid"} {
		rc, err := kubeconfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if rc.Host != host {
			t.Fatalf("got host %q, want %q", rc.Host, host)
		}
		cfg.APIServer = "https://override.invalid"
	}
}
