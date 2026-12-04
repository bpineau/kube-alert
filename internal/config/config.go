// Package config loads kube-alert settings from flags, environment variables, and YAML files.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// Options holds the settings shared by the command and its controllers.
type Options struct {
	APIServer      string `mapstructure:"api-server"`
	Kubeconfig     string `mapstructure:"kube-config"`
	DryRun         bool   `mapstructure:"dry-run"`
	HealthPort     int    `mapstructure:"healthcheck-port"`
	MetricsPort    int    `mapstructure:"metrics-port"`
	Prefix         string `mapstructure:"messages-prefix"`
	LeaderElection bool   `mapstructure:"leader-elect"`
	LeaseNamespace string `mapstructure:"leader-election-namespace"`
	Log            struct {
		Level  string
		Output string
		Server string
	}
	Datadog struct {
		APIKey string `mapstructure:"api-key"`
		AppKey string `mapstructure:"app-key"`
		Site   string
	}
}

const defaultConfig = "/etc/kube-alert/kube-alert.yaml"

// Parse resolves flags, environment variables, and YAML settings, in that order.
func Parse(args []string, output io.Writer) (Options, error) {
	var cfg Options
	f := pflag.NewFlagSet("kube-alert", pflag.ContinueOnError)
	f.SetOutput(output)
	f.Usage = func() {
		fmt.Fprintln(output, "Watch Kubernetes for failures and send alerts.")
		fmt.Fprintln(output, "\nUsage: kube-alert [flags]")
		f.PrintDefaults()
	}
	path := f.StringP("config", "c", defaultConfig, "Path to a YAML configuration file")
	f.StringP("api-server", "s", "", "Kubernetes API server URL")
	f.StringP("kube-config", "k", "", "Path to a kubeconfig file")
	f.BoolP("dry-run", "d", false, "Print alerts to stdout and skip delivery")
	f.IntP("healthcheck-port", "p", 0, "HTTP probe port (0 disables probes)")
	f.Int("metrics-port", 0, "Local Prometheus metrics port (0 disables metrics)")
	f.Bool("leader-elect", false, "Use a Lease to elect one active replica")
	f.String("leader-election-namespace", "", "Lease namespace (defaults to the Pod namespace)")
	f.StringP("messages-prefix", "m", "", "Text to prepend to alert titles")
	f.StringP("log-level", "v", "debug", "Log level: debug, info, warning, error, fatal, panic")
	f.StringP("log-output", "l", "stderr", "Log destination: stderr, stdout, syslog")
	f.StringP("log-server", "r", "", "UDP syslog address (host:port)")
	f.StringP("datadog-api-key", "i", "", "Datadog API key for event submission")
	f.StringP("datadog-app-key", "a", "", "Legacy application key (unused)")
	f.String("datadog-site", "datadoghq.com", "Datadog site for event submission")
	if err := f.Parse(args); err != nil {
		return cfg, err
	}
	if f.NArg() != 0 {
		return cfg, errors.New("unexpected positional argument")
	}

	v := viper.New()
	if f.Changed("config") {
		v.SetConfigType("yaml")
		v.SetConfigFile(*path)
	} else {
		v.SetConfigName("kube-alert")
		v.AddConfigPath("/etc/kube-alert")
		if home, err := os.UserHomeDir(); err == nil {
			v.AddConfigPath(home)
		}
		v.AddConfigPath(".")
	}
	if err := v.ReadInConfig(); err != nil {
		var missing viper.ConfigFileNotFoundError
		if f.Changed("config") || !errors.As(err, &missing) {
			return cfg, fmt.Errorf("read configuration: %w", err)
		}
	}
	f.VisitAll(func(flag *pflag.Flag) {
		if flag.Name == "config" {
			return
		}
		key := flag.Name
		for _, group := range []string{"log", "datadog"} {
			if rest, ok := strings.CutPrefix(key, group+"-"); ok {
				key = group + "." + rest
			}
		}
		// All names are declared above, so neither binding can fail.
		_ = v.BindPFlag(key, flag)
		env := "KUBE_ALERT_" + strings.ToUpper(strings.ReplaceAll(flag.Name, "-", "_"))
		names := []string{key, env}
		if key == "kube-config" {
			names = append(names, "KUBECONFIG")
		}
		if strings.Contains(key, ".") {
			legacy := strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
			oldName := strings.ReplaceAll(legacy, ".", "_DOT_")
			names = append(names, "KUBE_ALERT_"+oldName, "KUBE_ALERT_"+legacy)
		}
		_ = v.BindEnv(names...)
	})
	if err := v.UnmarshalExact(&cfg); err != nil {
		return cfg, fmt.Errorf("decode configuration: %w", err)
	}
	return cfg, cfg.validate()
}

func (cfg Options) validate() error {
	if cfg.HealthPort < 0 || cfg.HealthPort > 65535 ||
		cfg.MetricsPort < 0 || cfg.MetricsPort > 65535 {
		return errors.New("port must be between 0 and 65535")
	}
	if cfg.HealthPort != 0 && cfg.HealthPort == cfg.MetricsPort {
		return errors.New("probes and metrics need different ports")
	}
	if !slices.Contains([]string{"debug", "info", "warning", "warn", "error", "fatal", "panic"},
		cfg.Log.Level) {
		return fmt.Errorf("unknown log level %q", cfg.Log.Level)
	}
	if !slices.Contains([]string{"stdout", "stderr", "syslog"}, cfg.Log.Output) {
		return fmt.Errorf("unknown log destination %q", cfg.Log.Output)
	}
	if cfg.Log.Output == "syslog" && cfg.Log.Server == "" {
		return errors.New("syslog requires --log-server")
	}
	switch cfg.Datadog.Site {
	case "datadoghq.com", "us3.datadoghq.com", "us5.datadoghq.com", "datadoghq.eu",
		"ap1.datadoghq.com", "ap2.datadoghq.com", "uk1.datadoghq.com",
		"ddog-gov.com", "us2.ddog-gov.com":
	default:
		return fmt.Errorf("unknown Datadog site %q", cfg.Datadog.Site)
	}
	return nil
}
