# Components

Foundry manages the following core components for your infrastructure stack.

## OpenBAO

**Purpose**: Secrets management and secure storage

OpenBAO stores sensitive data including:
- API keys (PowerDNS, etc.)
- SSH keys
- Kubernetes tokens
- Service credentials

**Deployment**: Container on infrastructure host
**Default Port**: 8200

## PowerDNS

**Purpose**: Authoritative DNS server with API

PowerDNS provides:
- Infrastructure zone (openbao, dns, zot, k8s nodes)
- Kubernetes zone (wildcard for ingress)
- Split-horizon DNS support
- HTTP API for dynamic record management

**Deployment**: Container on infrastructure host
**Default Ports**: 53 (DNS), 8081 (API)

## Zot

**Purpose**: OCI registry for container images

Zot provides:
- Private container registry
- Pull-through cache for Docker Hub
- Kubernetes image source

**Deployment**: Container on infrastructure host
**Default Port**: 5000

**Storage**: Images are stored on the host in `data_dir` (default
`/var/lib/foundry-zot`), or in `storage.mount_path` when that is set. Foundry
mounts that directory into the container, so images survive restarts and
upgrades. Set either key directly under `components.zot` in `stack.yaml`, then
run `foundry component install zot` to apply it.

## K3s

**Purpose**: Lightweight Kubernetes distribution

K3s provides:
- Kubernetes cluster (control plane + workers)
- kube-vip for HA control plane VIP
- Pre-configured with Zot registry
- DNS integration for service discovery

**Deployment**: Native install on cluster nodes
**Default Port**: 6443 (API server)

### kube-vip

**Purpose**: Virtual IP for HA control plane

Provides a single stable IP for the Kubernetes API server across multiple control plane nodes.

## Contour

**Purpose**: Ingress controller for Kubernetes

Contour provides:
- HTTP/HTTPS ingress routing
- TLS termination
- Envoy-based proxy
- Gateway API support

**Deployment**: Helm chart in Kubernetes

Contour and Envoy each use a `512Mi` memory request and limit. Their CPU request
is `100m`, and their CPU limit is `500m`. Set resource overrides in the stack
configuration. Omitted resource entries retain the Foundry defaults:

```yaml
components:
  contour:
    values:
      contour:
        resources:
          requests: {cpu: 100m, memory: 512Mi}
          limits: {cpu: 500m, memory: 512Mi}
      envoy:
        resources:
          requests: {cpu: 100m, memory: 512Mi}
          limits: {cpu: 500m, memory: 512Mi}
```

Run `foundry component install contour` to apply these settings to an existing
release. Stack upgrades also use the saved settings. The chart still controls
the Envoy shutdown manager and init container resources.

### Envoy timeouts

Foundry writes the Envoy timeouts to `spec.envoy.timeouts` of the `contour`
ContourConfiguration. These timeouts apply to all listeners. The Foundry
defaults are:

| Key | ContourConfiguration field | Foundry default | Envoy default |
|---|---|---|---|
| `connection_idle` | `connectionIdleTimeout` | `300s` | `60s` |
| `stream_idle` | `streamIdleTimeout` | `300s` | `5m` |
| `request` | `requestTimeout` | not set | none |
| `max_connection_duration` | `maxConnectionDuration` | not set | none |
| `delayed_close` | `delayedCloseTimeout` | not set | `1s` |
| `connection_shutdown_grace_period` | `connectionShutdownGracePeriod` | not set | `5s` |
| `connect` | `connectTimeout` | not set | `2s` |

Set overrides in the stack configuration. Omitted keys keep the Foundry
defaults:

```yaml
components:
  contour:
    envoy_timeouts:
      connection_idle: 900s
      stream_idle: 900     # a number is seconds
      max_connection_duration: 2h
```

Each value is one of these:

- A number of seconds, for example `900` or `250000`.
- A Go duration, for example `300s`, `2h`, or `1h30m`. Each unit has no
  five-digit limit.
- `infinity`, to disable the timeout. `0` and `0s` also disable the timeout.
- `null` or `""`, to remove the field. Envoy then uses its own default.

Foundry validates the values before it changes the cluster. An unknown key or
a bad value stops the install with an error that names the key.

Contour reads the ContourConfiguration only when it starts. Foundry puts a hash
of the ContourConfiguration in the
`foundry.catalystcommunity.io/contour-config-hash` pod annotation. When the
configuration changes, Helm restarts the Contour controllers. Envoy gets the
new values from Contour and does not restart.

Do not set `request` globally. Routes set their own request timeouts. Keep
`stream_idle` at or below the request timeouts of the routes that need long
operations.

The ContourConfiguration has no global field for the upstream (backend) idle
connection timeout. Envoy keeps idle backend connections for 1 hour. If a
backend closes idle connections first and clients get HTTP 502, set a per-route
`timeoutPolicy.idleConnection` in an `HTTPProxy`, or add a retry on reset to
the route.

## Kyverno

New configurations enforce six policies: reserve the `default` namespace, reject
ServiceAccount token Secrets, and restrict seccomp, AppArmor, proc mounts, and
HTTP probe host overrides. The other 40 policies are disabled. Existing saved
policy selections remain in effect until an operator changes them.

Set policy states in the stack configuration, then run
`foundry stack policies apply`. This command updates Kyverno and applies the
saved selections. It does not upgrade other stack components. Kyverno component
upgrades must be allowed for this command.

The namespace policy checks creation and updates of namespaced resources.
Kubernetes can maintain its built-in resources in `default`. Events and policy
reports remain available. Deletion remains available for cleanup. The policy
does not scan existing resources in the background because its checks require
the identity from an admission request.

## cert-manager

**Purpose**: Automatic TLS certificate management

cert-manager provides:
- Certificate issuance and renewal
- Let's Encrypt integration
- Internal CA support

**Deployment**: Helm chart in Kubernetes

## Storage Components

### Longhorn

**Purpose**: Distributed block storage for Kubernetes

Longhorn provides:
- StorageClass for PersistentVolumeClaims
- Automatic replication across nodes
- Snapshot and backup capabilities
- No RAID required (handles redundancy)

**Deployment**: Helm chart in Kubernetes
**Namespace**: longhorn-system

### SeaweedFS

**Purpose**: S3-compatible object storage

SeaweedFS provides:
- S3 API for Velero backups
- S3 API for Loki log storage
- High performance and scalable
- Runs on Longhorn PVCs

**Deployment**: Helm chart in Kubernetes
**Namespace**: seaweedfs
**Default Port**: 8333 (S3 API)

## Observability Components

### Prometheus

**Purpose**: Metrics collection and alerting

Prometheus provides:
- Time-series metrics database
- Service discovery for Kubernetes
- Alerting rules
- PromQL query language

**Deployment**: Helm chart (kube-prometheus-stack)
**Namespace**: monitoring

### Loki

**Purpose**: Log aggregation

Loki provides:
- Centralized log storage
- LogQL query language
- Integration with Grafana
- S3 backend via SeaweedFS

**Deployment**: Helm chart in Kubernetes
**Namespace**: loki

### Grafana

**Purpose**: Observability dashboards

Grafana provides:
- Unified dashboards for metrics and logs
- Pre-configured Prometheus and Loki data sources
- Alerting and notification channels (configured via the `grafana.alerting`
  passthrough — see [Observability › Alerting](observability.md#alerting))

**Deployment**: Helm chart in Kubernetes
**Namespace**: monitoring

## Backup Components

### Velero

**Purpose**: Kubernetes backup and restore

Velero provides:
- Cluster backup and disaster recovery
- PVC snapshots
- Scheduled backups
- S3 backend via SeaweedFS

**Deployment**: Helm chart in Kubernetes
**Namespace**: velero

## DNS Components

### External-DNS

**Purpose**: Automatic DNS record management

External-DNS provides:
- Automatic DNS record creation for Ingress resources
- PowerDNS integration
- Cloudflare and other provider support

**Deployment**: Helm chart in Kubernetes
**Namespace**: external-dns
