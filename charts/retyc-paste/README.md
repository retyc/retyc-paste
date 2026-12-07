<p align="center"><img width="160" src="https://raw.githubusercontent.com/retyc/retyc-paste/master/.media/Retyc_Logo_Blue.png" alt="Retyc logo" /></p>

<p align="center">
  <a href="https://artifacthub.io/packages/helm/retyc-paste/retyc-paste"><img src="https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/retyc-paste" alt="Artifact Hub" /></a>
  <a href="https://github.com/retyc/retyc-paste/actions/workflows/ci.yml"><img src="https://github.com/retyc/retyc-paste/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/retyc/retyc-paste/blob/master/LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg" alt="License: AGPL-3.0" /></a>
</p>

# Retyc Paste Helm chart

Deploys [Retyc Paste](https://github.com/retyc/retyc-paste) on Kubernetes: a zero-knowledge
pastebin, end-to-end encrypted in the browser, with burn after reading, expiration, a REST
API and an MCP server. See it running at **[paste.retyc.com](https://paste.retyc.com)**.

- One small pod: a single static Go binary, about 15 MiB of memory.
- Pastes on a PersistentVolumeClaim or on any S3-compatible bucket.
- Safe defaults: non-root, read-only root filesystem, no capabilities, `restricted` Pod
  Security Standard, no ServiceAccount token.
- Ingress or Gateway API, HorizontalPodAutoscaler, PodDisruptionBudget, NetworkPolicy and
  Prometheus ServiceMonitor, all optional.
- The update strategy and the replica count are checked against the storage, so a rollout
  never hangs on a volume that cannot be attached twice.

## Requirements

- Kubernetes 1.30 or later
- Helm 3.8 or later

## Install

From the Helm repository, [retyc.github.io/retyc-paste](https://retyc.github.io/retyc-paste):

```sh
helm repo add retyc-paste https://retyc.github.io/retyc-paste
helm repo update
helm install retyc-paste retyc-paste/retyc-paste \
  --namespace retyc-paste --create-namespace \
  --set publicUrl=https://paste.example.com
```

Or from the OCI registry, with no repository to add (used in the examples below):

```sh
helm install retyc-paste oci://ghcr.io/retyc/charts/retyc-paste \
  --namespace retyc-paste --create-namespace \
  --set publicUrl=https://paste.example.com
```

Then check it and open it from your machine:

```sh
helm test retyc-paste --namespace retyc-paste
kubectl --namespace retyc-paste port-forward svc/retyc-paste 8080:80
# http://localhost:8080
```

Pin a chart version with `--version <x.y.z>`; list the default values with
`helm show values oci://ghcr.io/retyc/charts/retyc-paste`.

### A production-like example

```yaml
# values.yaml
publicUrl: https://paste.example.com

ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
  hosts:
    - host: paste.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: paste-example-com-tls
      hosts: [paste.example.com]

config:
  log_format: json
  # The pod network of your cluster: where the ingress controller connects from.
  trusted_proxies: [10.42.0.0/16]

storage:
  persistence:
    size: 5Gi
```

```sh
helm upgrade --install retyc-paste oci://ghcr.io/retyc/charts/retyc-paste \
  --namespace retyc-paste --create-namespace -f values.yaml
```

## Storage and replicas

Pastes live either in files on a volume (`storage.type=local`, the default) or in an S3
bucket (`storage.type=s3`). Every replica must see the same pastes, so what the storage
allows decides how many pods can run and how they are updated. The chart derives it from
your values and refuses a combination that cannot work:

| Storage | Replicas | Update strategy | Notes |
|---|---|---|---|
| `local`, `ReadWriteOnce` claim (default) | 1 | `Recreate` | The volume attaches to one node: the old pod stops before the new one starts (a few seconds of downtime per update). |
| `local`, `ReadWriteOncePod` claim | 1 | `Recreate` | Same, enforced by Kubernetes. |
| `local`, `ReadWriteMany` claim | 1 or more | `RollingUpdate` | Needs a StorageClass that supports it (NFS, CephFS, Longhorn RWX...). Zero-downtime updates. |
| `local`, no persistence (`emptyDir`) | 1 | `Recreate` | Pastes are lost when the pod is rescheduled. Demos and tests only. |
| `s3` | 1 or more | `RollingUpdate` | No volume at all. Recommended for high availability and autoscaling. |

`replicaCount` above 1 or `autoscaling.enabled=true` on storage that is not shared fails at
`helm install` with an explanation, rather than producing pods stuck in `ContainerCreating`
or replicas that each answer with their own pastes.

The workload is a Deployment in every case, never a StatefulSet: a StatefulSet would give
each replica its own volume, and a paste created on one pod would be a 404 on the others.

### Local storage, single replica (default)

```yaml
storage:
  type: local
  persistence:
    storageClass: ""        # cluster default
    accessModes: [ReadWriteOnce]
    size: 1Gi
```

The data directory is owned by the non-root user through `podSecurityContext.fsGroup`
(65532). On volumes that ignore `fsGroup` (some NFS exports, `hostPath`), make the directory
writable by uid or gid 65532 yourself.

Sizing: a paste is at most `max_size` (128 KiB by default), and creations are capped at
`rate_create_global` (1000 an hour), so the default settings write at most about 128 MiB an
hour, removed again when the pastes expire.

### Local storage, several replicas (ReadWriteMany)

```yaml
replicaCount: 2
storage:
  type: local
  persistence:
    storageClass: nfs-client
    accessModes: [ReadWriteMany]
    size: 5Gi
```

Writes and burn-after-reading rely on atomic renames, which shared filesystems such as NFS
and CephFS provide.

### Existing claim

```yaml
storage:
  persistence:
    existingClaim: my-pastes
    accessModes: [ReadWriteMany]   # the modes of that claim
```

The chart cannot read the claim at render time: declare its access modes, they drive the
update strategy and the replica check exactly as for a claim it creates.

### S3

```yaml
replicaCount: 2
storage:
  type: s3
  s3:
    endpoint: https://s3.fr-par.scw.cloud
    region: fr-par
    bucket: my-pastes            # must exist
    existingSecret: paste-s3     # keys: access-key, secret-key
```

```sh
kubectl --namespace retyc-paste create secret generic paste-s3 \
  --from-literal=access-key=... --from-literal=secret-key=...
```

- `storage.s3.accessKey` / `secretKey` let the chart create the Secret instead; prefer
  `existingSecret` so the keys stay out of your values and of the Helm release.
- Leave all three empty to use ambient credentials, e.g. an IAM role bound to the
  ServiceAccount (`serviceAccount.annotations."eks.amazonaws.com/role-arn"`).
- Self-hosted endpoints (RustFS, Garage, Ceph) usually need `usePathStyle: true`.
- Add a bucket lifecycle rule as a safety net, as described in the
  [security model](https://github.com/retyc/retyc-paste#security-model).

### Keeping pastes on uninstall

`helm uninstall` deletes the claim created by the chart, and its pastes. Set
`storage.persistence.retain=true` to keep it (`helm.sh/resource-policy: keep`), or bring
your own claim with `existingClaim`.

## Exposing the instance

retyc-paste must own the root of its origin (no sub-path): give it its own host name and
set `publicUrl` to it. With the Ingress enabled and no `publicUrl`, the first Ingress host
is used.

**Set `config.trusted_proxies`.** Behind an ingress controller or a gateway, the server sees
the address of the proxy: without this setting every visitor shares one rate-limit bucket
(two pastes a minute for everybody). Give it the CIDRs your proxy connects from, usually
the pod network of the cluster:

```yaml
config:
  trusted_proxies: [10.42.0.0/16]
```

The proxy must set `X-Forwarded-For` itself, as ingress controllers and gateways do by
default.

Gateway API instead of an Ingress:

```yaml
publicUrl: https://paste.example.com
httpRoute:
  enabled: true
  parentRefs:
    - name: public
      namespace: gateway-system
  hostnames: [paste.example.com]
```

Health probes and metrics are served on a second, private port (9090) that the Service,
the Ingress and the HTTPRoute never route.

## Configuration

Every [application setting](https://github.com/retyc/retyc-paste#configuration) goes under
`config`, by its configuration key in snake_case; lists are joined for you:

```yaml
config:
  max_size: 1MiB
  expirations: [5m, 1h, 1d, 1w]
  default_expiration: 1h
  allow_server_encryption: false   # zero-knowledge only: refuse plaintext on the API
  mcp_enabled: false               # no hosted /mcp endpoint
  rate_create: 10/m
```

They are rendered into a ConfigMap of `RETYC_PASTE_*` variables, and the pods restart when
it changes. Settings the chart owns (`listen`, `metrics_listen`, `public_url`, `storage`,
`data_dir`, `s3_*`, `head_html_file`) have their own values and are refused under `config`.

Rate limits are counted in memory by each pod: with N replicas a client can get up to N
times the configured rates.

`headHtml` adds tags to the `<head>` of every page; read the warning in
[`values.yaml`](values.yaml) before using it.

## Monitoring

```yaml
metrics:
  serviceMonitor:
    enabled: true
    labels:
      release: prometheus     # the label your Prometheus selects
```

This creates a separate ClusterIP Service for the private port and a ServiceMonitor
(Prometheus Operator). Without the operator, set `metrics.service.enabled=true` and scrape
`<release>-retyc-paste-metrics:9090/metrics`. The metrics are listed in the
[specification](https://github.com/retyc/retyc-paste/blob/master/docs/SPEC.md#metrics); a
useful alert is `retyc_paste_purge_last_success_timestamp_seconds` getting old.

With `networkPolicy.enabled=true`, allow your Prometheus in `networkPolicy.metricsFrom`.

## Values

The most used values. The complete, commented list is in [`values.yaml`](values.yaml), and
[`values.schema.json`](values.schema.json) validates what you pass at install time.

| Key | Default | Description |
|---|---|---|
| `image.repository` | `ghcr.io/retyc/retyc-paste` | Image repository |
| `image.tag` | chart `appVersion` | Image tag |
| `image.digest` | `""` | Image digest, takes precedence over the tag |
| `replicaCount` | `1` | Replicas; more than one requires shared storage |
| `updateStrategy` | `{}` | Deployment strategy; empty: derived from the storage |
| `publicUrl` | `""` | Public origin of the instance. **Set it in production** |
| `config` | `{log_format: json}` | Application settings, by snake_case key |
| `headHtml` | `""` | HTML added to the `<head>` of every page |
| `storage.type` | `local` | `local` or `s3` |
| `storage.persistence.enabled` | `true` | Use a PersistentVolumeClaim (`false`: `emptyDir`) |
| `storage.persistence.existingClaim` | `""` | Existing claim to use |
| `storage.persistence.storageClass` | `""` | StorageClass (empty: default, `-`: none) |
| `storage.persistence.accessModes` | `[ReadWriteOnce]` | Access modes; `ReadWriteMany` allows several replicas |
| `storage.persistence.size` | `1Gi` | Size of the claim |
| `storage.persistence.retain` | `false` | Keep the claim on uninstall |
| `storage.s3.endpoint` | `""` | S3 endpoint (required with `s3`) |
| `storage.s3.bucket` | `""` | S3 bucket (required with `s3`) |
| `storage.s3.region` | `""` | S3 region |
| `storage.s3.prefix` | `""` | Key prefix inside the bucket |
| `storage.s3.usePathStyle` | `false` | Path-style addressing |
| `storage.s3.existingSecret` | `""` | Secret holding the credentials |
| `storage.s3.accessKey` / `secretKey` | `""` | Credentials stored in a Secret created by the chart |
| `service.type` / `service.port` | `ClusterIP` / `80` | Public Service |
| `ingress.enabled` | `false` | Create an Ingress (`className`, `annotations`, `hosts`, `tls`) |
| `httpRoute.enabled` | `false` | Create a Gateway API HTTPRoute (`parentRefs`, `hostnames`) |
| `resources` | requests `10m` / `32Mi` | Resource requests and limits |
| `autoscaling.enabled` | `false` | HorizontalPodAutoscaler (shared storage only) |
| `podDisruptionBudget.enabled` | `false` | PodDisruptionBudget |
| `metrics.serviceMonitor.enabled` | `false` | Prometheus Operator ServiceMonitor |
| `metrics.service.enabled` | `false` | ClusterIP Service for the private port |
| `networkPolicy.enabled` | `false` | Restrict the traffic entering the pods |
| `serviceAccount.create` | `true` | Create a ServiceAccount (`annotations` for IAM roles) |
| `podSecurityContext` / `securityContext` | hardened | Non-root 65532, read-only root filesystem |
| `extraEnv`, `extraEnvFrom`, `extraVolumes`, `extraVolumeMounts`, `extraObjects` | `[]` | Escape hatches |
| `nodeSelector`, `tolerations`, `affinity`, `topologySpreadConstraints`, `priorityClassName` | | Scheduling |

## Upgrade

```sh
helm upgrade retyc-paste oci://ghcr.io/retyc/charts/retyc-paste \
  --namespace retyc-paste --reuse-values --version <x.y.z>
```

The chart version and the application version are independent: `appVersion` is the
retyc-paste release deployed by default, `image.tag` overrides it. Changes are listed on
[Artifact Hub](https://artifacthub.io/packages/helm/retyc-paste/retyc-paste?modal=changelog).

Changing `storage.persistence.accessModes`, `storageClass` or `size` of an existing release
does not migrate the claim (most of its fields are immutable): create the new claim, copy
the data, and point `existingClaim` at it.

## Uninstall

```sh
helm uninstall retyc-paste --namespace retyc-paste
```

## Verify the chart

Chart versions on the OCI registry are signed with [cosign](https://docs.sigstore.dev/)
(keyless, GitHub OIDC), like the container image they deploy:

```sh
cosign verify ghcr.io/retyc/charts/retyc-paste:<x.y.z> \
  --certificate-identity-regexp 'https://github.com/retyc/retyc-paste/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Development

From the repository root: `make chart-lint` (lint, render every `ci/` value set) and
`make chart-test` (unit tests, needs the
[helm-unittest](https://github.com/helm-unittest/helm-unittest) plugin). Releases are
described in [docs/releasing-helm-chart.md](https://github.com/retyc/retyc-paste/blob/master/docs/releasing-helm-chart.md).

## License

[AGPL-3.0-only](https://github.com/retyc/retyc-paste/blob/master/LICENSE) - © Retyc / TripleStack SAS
