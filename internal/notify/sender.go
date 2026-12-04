// Package notify logs alerts and sends them to Datadog when configured.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// Sender writes alerts locally and optionally submits them to Datadog.
type Sender struct {
	Logger   *slog.Logger
	Output   io.Writer
	Prefix   string
	DryRun   bool
	APIKey   string
	Endpoint string
}

var httpClient = &http.Client{
	Timeout: 10 * time.Second,
	// An intake redirect must never forward the API key to another host.
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// Send returns a delivery error so the controller can retry a current alert.
func (s Sender) Send(ctx context.Context, title, message string) error {
	if s.Prefix != "" {
		title = s.Prefix + " " + title
	}
	if s.DryRun {
		_, err := fmt.Fprintf(s.Output, "%s: %s\n", title, message)
		return err
	}
	var logErr error
	h := s.Logger.Handler()
	if h.Enabled(ctx, slog.LevelError) {
		// A log-only alert needs a retry if the underlying write fails.
		record := slog.NewRecord(time.Now(), slog.LevelError, title, 0)
		record.Add("message", message)
		logErr = h.Handle(ctx, record)
	}
	if s.APIKey == "" {
		return logErr
	}
	return s.post(ctx, title, message)
}

func (s Sender) post(ctx context.Context, title, message string) error {
	data := map[string]any{
		"type": "event",
		"attributes": map[string]any{
			"title": limit(title, 500), "message": limit(message, 4000),
			"category": "alert", "attributes": map[string]string{"status": "error"},
			"integration_id": "custom-events",
			"tags":           []string{"context:kubernetes", "origin:kube-alert"},
		},
	}
	body, err := json.Marshal(map[string]any{"data": data})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoint,
		bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DD-API-KEY", s.APIKey)
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("submit Datadog event: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("submit Datadog event: HTTP %s", resp.Status)
	}
	return nil
}

func limit(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
