package monitor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
)

type apiProbe struct {
	transport http.RoundTripper
	url       string
	interval  time.Duration
	send      Send
}

// ProbeAPI checks the API server's readiness from the active replica.
func ProbeAPI(mgr ctrl.Manager, send Send) error {
	base, _, err := rest.DefaultServerUrlFor(mgr.GetConfig())
	if err != nil {
		return err
	}
	transport := mgr.GetHTTPClient().Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	return mgr.Add(&apiProbe{
		transport: transport, url: base.JoinPath("readyz").String(),
		interval: 5 * time.Second, send: send,
	})
}

func (p *apiProbe) Start(ctx context.Context) error {
	var reported bool
	wait.UntilWithContext(ctx, func(ctx context.Context) {
		probeErr := p.check(ctx)
		if probeErr == nil {
			reported = false
			return
		}
		if ctx.Err() != nil || reported {
			return
		}
		if err := p.send(ctx, "API server failure", probeErr.Error()); err != nil {
			ctrl.LoggerFrom(ctx).Error(err, "Could not deliver API readiness alert")
			return
		}
		reported = true
	}, p.interval)
	return nil
}

func (p *apiProbe) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return err
	}
	// A redirect to a login page must fail the probe at the original endpoint.
	resp, err := p.transport.RoundTrip(req)
	if err != nil {
		return fmt.Errorf("check API readiness: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API readiness probe returned HTTP %s", resp.Status)
	}
	return nil
}
