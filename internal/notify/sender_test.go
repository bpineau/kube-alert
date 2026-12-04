package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDatadogEvent(t *testing.T) {
	var logs bytes.Buffer
	s := Sender{Prefix: "staging", Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	s.APIKey = "test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v2/events" ||
			r.Header.Get("DD-API-KEY") != "test-key" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var payload struct {
			Data struct {
				Type       string
				Attributes struct {
					Title, Message, Category string
					Attributes               struct{ Status string }
					Tags                     []string
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		a := payload.Data.Attributes
		if payload.Data.Type != "event" || a.Title != "staging Pod failure" ||
			a.Message != "default/app: Pending" || a.Category != "alert" ||
			a.Attributes.Status != "error" || len(a.Tags) != 2 {
			t.Errorf("unexpected event: %+v", payload)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	s.Endpoint = server.URL + "/api/v2/events"
	if err := s.Send(t.Context(), "Pod failure", "default/app: Pending"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "staging Pod failure") {
		t.Fatalf("missing local alert in %q", logs.String())
	}
}

func TestDryRunAndLogOnly(t *testing.T) {
	var out bytes.Buffer
	s := Sender{DryRun: true, Output: &out, APIKey: "test-key"}
	if err := s.Send(t.Context(), "Pod failure", "default/app: Pending"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Pod failure: default/app: Pending\n" {
		t.Fatal(out.String())
	}
	s = Sender{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := s.Send(t.Context(), "Pod failure", "default/app: Pending"); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	s := Sender{APIKey: "private", Endpoint: server.URL, Logger: slog.Default()}
	err := s.Send(t.Context(), "title", "detail")
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected rate limit error, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Send(ctx, "title", "detail"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestDatadogFieldLimits(t *testing.T) {
	if got := limit(strings.Repeat("é", 501), 500); got != strings.Repeat("é", 500) {
		t.Fatal("event title was truncated inside a UTF-8 character")
	}
}

func TestRedirectKeepsAPIKeyAtIntake(t *testing.T) {
	dest := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("followed the intake redirect")
	}))
	defer dest.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
	}))
	defer src.Close()
	s := Sender{APIKey: "test-key", Endpoint: src.URL, Logger: slog.Default()}
	if err := s.Send(t.Context(), "title", "detail"); err == nil {
		t.Fatal("redirect counted as delivery")
	}
}

type brokenLog struct{ err error }

func (w brokenLog) Write([]byte) (int, error) { return 0, w.err }

func TestLogOnlyDeliveryFailure(t *testing.T) {
	failure := errors.New("log is full")
	log := slog.New(slog.NewJSONHandler(brokenLog{failure}, nil))
	s := Sender{Logger: log}
	err := s.Send(t.Context(), "Node failure", "worker: Ready=False")
	if !errors.Is(err, failure) {
		t.Fatalf("expected a retryable log error, got %v", err)
	}
}
