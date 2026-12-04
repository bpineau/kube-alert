# kube-alert

kube-alert watches Pods and Nodes across a Kubernetes cluster. It logs failures and can
send them to Datadog as events. To see the alerts it would send for your current cluster, run:

```sh
make build
./kube-alert --dry-run
```

The build requires Go 1.27.4 or later. Outside a cluster, kube-alert uses the current context
from your kubeconfig. Inside a Pod, it can use the Pod's service account.

## What triggers an alert?

| Resource | Alert conditions |
| --- | --- |
| Pod | Pending, Failed, or Unknown phase, a container waiting with a reason, or a nonzero exit. |
| Container | A running container restarted in the last 15 minutes. Includes init containers. |
| Node | Ready is false or unknown, or a pressure or network condition is true or unknown. |
| Control plane | The API server fails its readiness check, or a visible component Pod is unready. |

Each Pod gets 15 minutes from creation to start, including time spent waiting for a Node.
kube-alert schedules a check when that grace period ends, even if the Pod has not changed.
Alerts include the namespace and Pod name, plus the container, scheduling, or phase detail
when Kubernetes provides it. Completed and terminating Pods are ignored.

Node checks cover memory, disk, and PID pressure, network availability, and the legacy
`OutOfDisk` condition. The active replica checks the API server's `/readyz` endpoint every
five seconds after startup. It also checks readiness for Pods in `kube-system` whose `component`
label is `etcd`, `kube-apiserver`, `kube-scheduler`, or `kube-controller-manager`. On managed
clusters, visibility into individual components depends on which Pods the provider exposes.

kube-alert sends one alert for the current failure on each object. A change in the reported
failure, a recurrence after recovery, or a replacement object can trigger a new alert.
The controllers retry failed deliveries with backoff and check the latest Kubernetes state
before each attempt. Delivery is best effort. A retry can repeat a local log entry, and a
restart or leader change can report ongoing failures again.

## Configuration

Run `./kube-alert --help` for the flags, short options, and defaults. Flags take precedence
over environment variables, which take precedence over YAML. To select a file explicitly,
use `--config`. Otherwise, kube-alert looks for `kube-alert.yaml` in `/etc/kube-alert`, your
home directory, and the working directory, in that order.

```yaml
messages-prefix: staging
healthcheck-port: 8081
log:
  output: stderr
  level: info
datadog:
  site: datadoghq.eu
```

Environment variable names start with `KUBE_ALERT_`. Use uppercase letters and replace
hyphens and dots with underscores. For example, `KUBE_ALERT_LOG_LEVEL=info` sets
`log.level`. The legacy dotted and `_DOT_` spellings for nested keys still work.
`KUBECONFIG` accepts the usual list of kubeconfig files. Use `--kube-config` to select
a file or `--api-server` to override the server URL.

Logs are JSON on stderr by default. Choose `--log-output=stdout` for stdout, or
`--log-output=syslog --log-server=127.0.0.1:514` for UDP syslog. Dry runs print alerts as
plain text on stdout. Set `KUBE_ALERT_DATADOG_API_KEY` to enable Datadog delivery and
`KUBE_ALERT_DATADOG_SITE` to select your Datadog site (the default is `datadoghq.com`).
The Events API requires only an API key. Existing configurations may retain `datadog.app-key`.

## Run in Kubernetes

Build the image and make it available to your cluster. For a local kind cluster:

```sh
docker build -t kube-alert:local .
kind load docker-image kube-alert:local
kubectl apply -f deploy/rbac.yaml
kubectl apply -f deploy/deployment.yaml
kubectl -n kube-system rollout status deployment/kube-alert
kubectl -n kube-system logs deployment/kube-alert
```

For a remote cluster, push the image to your registry and set `image` in
`deploy/deployment.yaml` to that reference before applying it. Inject the Datadog API key
from a Kubernetes Secret if you want to send events.

The example uses a dedicated service account and elects a leader using a Lease in
`kube-system`. You can scale the Deployment to run standby replicas. All replicas cache
Pods and Nodes. Only the leader evaluates alerts. The cluster role grants list and watch
access to Pods and Nodes and read access to `/readyz`. Lease and event writes are scoped
to the deployment namespace.

Enable probes with `--healthcheck-port`. Use `/health` for liveness and `/readyz` for
readiness after the Pod and Node caches have synced. Set `--metrics-port` to expose
Prometheus metrics on the loopback interface. Both ports default to zero (disabled).

## Development

```sh
make fmt          # Format Go source files.
make lint         # Run the same linters as CI, including package docs and variable shadowing.
make test         # Run unit tests with the race detector.
make integration  # Run all tests against a local API server and measure coverage.
make verify       # Run the same Go checks as CI and build the binary.
```

Install golangci-lint v2.15.0 to run `make lint` or `make verify`. The integration target
downloads Kubernetes 1.37.0 test binaries on first use. To use an existing installation,
set `KUBEBUILDER_ASSETS` to the directory containing those binaries. The suite starts its
own API server and etcd. It exercises the shipped RBAC, leader election, watches, probes,
metrics, and shutdown. Datadog delivery is tested against a local HTTP server. CI requires
at least 90% statement coverage.
