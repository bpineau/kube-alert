package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"log/syslog"

	"github.com/bpineau/kube-alert/internal/config"
)

func openLogger(cfg config.Options, stdout, stderr io.Writer) (*slog.Logger, io.Closer, error) {
	out := stderr
	var closer io.Closer
	switch cfg.Log.Output {
	case "stdout":
		out = stdout
	case "syslog":
		w, err := syslog.Dial("udp", cfg.Log.Server, syslog.LOG_USER, "kube-alert")
		if err != nil {
			return nil, nil, fmt.Errorf("open syslog: %w", err)
		}
		out, closer = syslogOutput{w}, w
	}
	level := map[string]slog.Level{
		"debug": slog.LevelDebug, "info": slog.LevelInfo,
		"warning": slog.LevelWarn, "warn": slog.LevelWarn, "error": slog.LevelError,
		"fatal": slog.LevelError + 4, "panic": slog.LevelError + 8,
	}[cfg.Log.Level]
	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level})
	return slog.New(handler), closer, nil
}

type syslogOutput struct{ *syslog.Writer }

// The JSON handler writes one record at a time. Preserve its severity in the syslog header.
func (w syslogOutput) Write(data []byte) (int, error) {
	var record struct{ Level slog.Level }
	if err := json.Unmarshal(data, &record); err != nil {
		return 0, err
	}
	send := w.Info
	switch {
	case record.Level >= slog.LevelError:
		send = w.Err
	case record.Level >= slog.LevelWarn:
		send = w.Warning
	case record.Level < slog.LevelInfo:
		send = w.Debug
	}
	if err := send(string(data)); err != nil {
		return 0, err
	}
	return len(data), nil
}
