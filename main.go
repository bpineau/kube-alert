// Command kube-alert watches a Kubernetes cluster and reports failures.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	"github.com/spf13/pflag"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/bpineau/kube-alert/internal/config"
	"github.com/bpineau/kube-alert/internal/monitor"
	"github.com/bpineau/kube-alert/internal/notify"
)

func main() {
	if err := run(ctrl.SetupSignalHandler(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "kube-alert:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, err := config.Parse(args, stdout)
	if errors.Is(err, pflag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	logger, closer, err := openLogger(cfg, stdout, stderr)
	if err != nil {
		return err
	}
	if closer != nil {
		defer closer.Close()
	}
	log := logr.FromSlogHandler(logger.Handler())
	ctrl.SetLogger(log)
	cluster, err := kubeconfig(cfg)
	if err != nil {
		return fmt.Errorf("load Kubernetes credentials: %w", err)
	}
	mgr, err := ctrl.NewManager(cluster, ctrl.Options{
		Logger: log,
		Cache: cache.Options{
			DefaultTransform:            cache.TransformStripManagedFields(),
			ReaderFailOnMissingInformer: true,
		},
		HealthProbeBindAddress: listenAddress("", cfg.HealthPort),
		LivenessEndpointName:   "/health",
		Metrics: metrics.Options{
			BindAddress: listenAddress("127.0.0.1", cfg.MetricsPort),
		},
		LeaderElection:          cfg.LeaderElection,
		LeaderElectionID:        "kube-alert",
		LeaderElectionNamespace: cfg.LeaseNamespace,
		// Give the leader time to detect an API outage and deliver the alert
		// before failed Lease renewals shut down the manager.
		RenewDeadline: new(30 * time.Second),
		LeaseDuration: new(40 * time.Second),
	})
	if err != nil {
		return fmt.Errorf("create controller manager: %w", err)
	}
	sender := notify.Sender{
		Logger: logger, Output: stdout, Prefix: cfg.Prefix, DryRun: cfg.DryRun,
		APIKey:   cfg.Datadog.APIKey,
		Endpoint: "https://event-management-intake." + cfg.Datadog.Site + "/api/v2/events",
	}
	if err := mgr.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return err
	}
	if err := monitor.Watch(ctx, mgr, sender.Send); err != nil {
		return err
	}
	if err := monitor.ProbeAPI(mgr, sender.Send); err != nil {
		return err
	}
	return mgr.Start(ctx)
}

func kubeconfig(cfg config.Options) (*rest.Config, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	paths := filepath.SplitList(cfg.Kubeconfig)
	switch len(paths) {
	case 0:
	case 1:
		rules.ExplicitPath = paths[0]
	default:
		rules.Precedence = paths
	}
	overrides := &clientcmd.ConfigOverrides{}
	overrides.ClusterInfo.Server = cfg.APIServer
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides).
		ClientConfig()
}

func listenAddress(host string, port int) string {
	if port == 0 {
		return "0"
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}
