package monitor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIReadinessTransitions(t *testing.T) {
	var checks atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/readyz" {
			t.Errorf("unexpected probe path: %s", r.URL.Path)
		}
		if checks.Add(1) != 4 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var sends int
	p := apiProbe{transport: server.Client().Transport, url: server.URL + "/prefix/readyz",
		interval: time.Millisecond}
	p.send = func(_ context.Context, title, msg string) error {
		sends++
		if msg == "" || title != "API server failure" {
			t.Errorf("unexpected alert: %q, %q", title, msg)
		}
		switch sends {
		case 1:
			return errors.New("intake unavailable")
		case 3:
			cancel()
		}
		return nil
	}
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if sends != 3 || checks.Load() != 5 {
		t.Fatalf("got %d alerts in %d probes", sends, checks.Load())
	}
}

func TestProbeRejectsRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("followed the readiness redirect")
	}))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer s.Close()
	probe := apiProbe{transport: s.Client().Transport, url: s.URL}
	if err := probe.check(t.Context()); err == nil {
		t.Fatal("redirect counted as a healthy API server")
	}
}
