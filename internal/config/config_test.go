package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func TestPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := "dry-run: true\nlog:\n  level: debug\n  output: stdout\nhealthcheck-port: 8080\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBE_ALERT_LOG_LEVEL", "warning")
	t.Setenv("KUBE_ALERT_LOG_DOT_OUTPUT", "stderr")
	t.Setenv("KUBE_ALERT_HEALTHCHECK_PORT", "8081")
	cfg, err := Parse([]string{"-c", path, "-p", "8082"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DryRun || cfg.HealthPort != 8082 || cfg.Log.Level != "warning" ||
		cfg.Log.Output != "stderr" {
		t.Fatal("flags, environment, and YAML did not resolve in precedence order")
	}
}

func TestUsageAndInvalidOptions(t *testing.T) {
	var help bytes.Buffer
	_, err := Parse([]string{"--help"}, &help)
	if !errors.Is(err, pflag.ErrHelp) || !strings.Contains(help.String(), "--log-level") {
		t.Fatalf("help: %v, %q", err, help.String())
	}
	for _, args := range [][]string{
		{"--typo"}, {"extra"}, {"--healthcheck-port=-1"}, {"--metrics-port=65536"},
		{"--log-level=loud"}, {"--log-output=file"}, {"--log-output=syslog"},
		{"--metrics-port=8000", "-p", "8000"}, {"--datadog-site=example.org"},
		{"--config", filepath.Join(t.TempDir(), "absent.yaml")},
	} {
		if _, err := Parse(args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, data := range []string{"[bad yaml", "log:\n  typo: true", "dry-run: maybe"} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Parse([]string{"-c", path}, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestBinaryAlongsideOptionalConfig(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	if err := os.WriteFile("kube-alert", []byte{0x7f, 'E', 'L', 'F', 0}, 0700); err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(nil, &bytes.Buffer{})
	if err != nil || cfg.Log.Output != "stderr" {
		t.Fatalf("default configuration: %q, %v", cfg.Log.Output, err)
	}
	data := []byte("log:\n  output: stdout\n")
	if err := os.WriteFile("kube-alert.yaml", data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Parse(nil, &bytes.Buffer{})
	if err != nil || cfg.Log.Output != "stdout" {
		t.Fatalf("local configuration: %q, %v", cfg.Log.Output, err)
	}
}
