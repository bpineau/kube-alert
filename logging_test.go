package main

import (
	"bytes"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/bpineau/kube-alert/internal/config"
)

func TestLogOutputAndLevel(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cfg := config.Options{}
	cfg.Log.Output, cfg.Log.Level = "stdout", "warning"
	log, _, err := openLogger(cfg, &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	log.Info("skip")
	log.Warn("keep")
	lines := stdout.String()
	if strings.Contains(lines, "skip") || !strings.Contains(lines, "keep") || stderr.Len() > 0 {
		t.Fatalf("unexpected output: %q, %q", stdout.String(), stderr.String())
	}
}

func TestSyslog(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cfg := config.Options{}
	cfg.Log.Output, cfg.Log.Server, cfg.Log.Level = "syslog", conn.LocalAddr().String(), "debug"
	log, closer, err := openLogger(cfg, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	for level, priority := range map[slog.Level]string{
		slog.LevelDebug: "<15>", slog.LevelInfo: "<14>",
		slog.LevelWarn: "<12>", slog.LevelError: "<11>",
	} {
		log.Log(t.Context(), level, "test alert")
		n, _, err := conn.ReadFrom(buf)
		line := string(buf[:n])
		if err != nil || !strings.HasPrefix(line, priority) ||
			!strings.Contains(line, "test alert") {
			t.Fatalf("syslog datagram: %q, %v", line, err)
		}
	}
}
