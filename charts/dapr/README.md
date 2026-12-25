# Introduction

This chart deploys the Dapr control plane system services on a Kubernetes cluster using the Helm package manager.

## Chart Details

This chart installs Dapr via "child-charts":

* Dapr Component and Configuration Kubernetes CRDs
* Dapr Operator
* Dapr Sidecar injector
* Dapr Sentry
* Dapr Placement
* Dapr Scheduler

## Prerequisites

* Kubernetes cluster with RBAC (Role-Based Access Control) enabled is required
* Helm 3.4.0 or newer

## Resources Required
The chart deploys pods that consume minimum resources as specified in the resources configuration parameter.

## Install the Chart

Ensure Helm is initialized in your Kubernetes cluster.

For more details on initializing Helm, [read the Helm docs](https://helm.sh/docs/)

1. Add dapr.github.io as an helm repo
    ```
    helm repo add dapr https://dapr.github.io/helm-charts/
    helm repo update
    ```

2. Install the Dapr chart on your cluster in the dapr-system namespace:
    ```
    helm install dapr dapr/dapr --namespace dapr-system --create-namespace --wait
    ```

## Verify installation

Once the chart is installed, verify the Dapr control plane system service pods are running in the `dapr-system` namespace:
```
kubectl get pods --namespace dapr-system
```

## Uninstall the Chart

To uninstall/delete the `dapr` release:
```
helm uninstall dapr -n dapr-system
```

## Upgrade the charts

Follow the upgrade HowTo instructions in [Upgrade Dapr with Helm](https://docs.dapr.io/operations/hosting/kubernetes/kubernetes-production/#upgrade-dapr-with-helm).


## Resource configuration
By default, all deployments are configured with blank `resources` attributes, which means that pods will consume as much cpu and memory as they want. This is probably fine for a local development or a non-production setup, but for production you should configure them. Consult Dapr docs and [Kubernetes docs](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/) for guidance on setting these values.

For example, in order to configure the `memory.requests` setting for the `dapr-operator` deployment, configure a values.yml file with the following:
```yaml
dapr_operator:
  resources:
    requests:
      memory: 200Mi
```

## Configuration

The Helm chart has the follow configuration options that can be supplied:

### Global options:
| Parameter                                     | Description                                                                                                                                                                                             | Default                 |
|-----------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------------------|
| `global.registry`                             | Docker image registry                                                                                                                                                                                   | `ghcr.io/dapr`      |
| `global.tag`                                  | Docker image version tag                                                                                                                                                                                | latest release          |
| `global.logAsJson`                            | Json log format for control plane services                                                                                                                                                              | `false`                 |
| `global.imagePullPolicy`                      | Global Control plane service imagePullPolicy                                                                                                                                                            | `IfNotPresent`          |
| `global.imagePullSecrets`                     | Control plane service images pull secrets for docker registry. Its value can be: a string with single imagePullSecret, an array of `{name: pullSecret}` maps (Kubernetes-style), or an array of strings | `[]` |
| `global.ha.enabled`                           | Highly Availability mode enabled for control plane                                                                                                                                                      | `false`                 |
| `global.ha.replicaCount`                      | Number of replicas of control plane services in Highly Availability mode<br>Note that Dapr Placement always has 3 replicas in HA mode, and Dapr Scheduler always has 3 replicas, with or without HA mode. These numbers cannot be configured.                                          | `3`                   |
| `global.ha.podAntiAffinityPolicy`             | Pod anti-affinity scheduling policy: `preferredDuringSchedulingIgnoredDuringExecution` (soft) or `requiredDuringSchedulingIgnoredDuringExecution` (hard). Applies to Dapr Placement and Dapr Scheduler. The other services always use the soft policy.                                                 | `preferredDuringSchedulingIgnoredDuringExecution` |
| `global.ha.topologyKey` | Topology key of the pod anti-affinity rules. Dapr Scheduler always has a pod anti-affinity rule. The other services have one only in HA mode. | `topology.kubernetes.io/zone` |
| `global.ha.disruption.minimumAvailable`       | Minimum amount of available instances for control plane. This can either be effective count or %. If you set it, set `global.ha.disruption.maximumUnavailable` to `""`, because Kubernetes accepts only one of the two in a PodDisruptionBudget.                                                                                                       | ``             |
| `global.ha.disruption.maximumUnavailable`     | Maximum amount of instances that are allowed to be unavailable for control plane. This can either be effective count or %.                                                                              | `25%`             |
| `global.prometheus.enabled`                   | Prometheus metrics enablement for control plane services                                                                                                                                                | `true`                  |
| `global.prometheus.port`                      | Prometheus scrape http endpoint port                                                                                                                                                                    | `9090`                  |
| `global.mtls.enabled`                         | Mutual TLS enablement                                                                                                                                                                                   | `true`                  |
| `global.mtls.workloadCertTTL`                 | TTL for workload cert                                                                                                                                                                                   | `24h`                   |
| `global.mtls.allowedClockSkew`                | Allowed clock skew for workload cert rotation                                                                                                                                                           | `15m`                   |
| `global.mtls.controlPlaneTrustDomain `        | Trust domain for control plane                                                                                                                                                                          | `cluster.local`         |
| `global.mtls.sentryAddress`                   | Sentry address for control plane. If empty, the chart uses `dapr-sentry.<release namespace>.svc.cluster.local:443`.                                                                                                                                                                        | `""` |
| `global.mtls.mountSentryVolume`                | Gates whether the sentry bound service account token volume is mounted to control plane pods                                                                                                            | `true` |
| `global.extraVolumes.sentry`                  | Array of extra volumes to make available to sentry pods                                                                                                                                                 | `[]`                    |
| `global.extraVolumes.placement`               | Array of extra volumes to make available to placement pods                                                                                                                                              | `[]`                    |
| `global.extraVolumes.operator`                | Array of extra volumes to make available to operator pods                                                                                                                                               | `[]`                    |
| `global.extraVolumes.injector`                | Array of extra volumes to make available to sidecar injector pods                                                                                                                                       | `[]`                    |
| `global.extraVolumes.scheduler`               | Array of extra volumes to make available to scheduler pods                                                                                                                                       | `[]`                    |
| `global.extraVolumeMounts.sentry`             | Array of extra volume mounts to make available to sentry pod containers                                                                                                                                 | `[]`          |
| `global.extraVolumeMounts.placement`          | Array of extra volume mounts to make available to placement pod containers                                                                                                                              | `[]`          |
| `global.extraVolumeMounts.operator`           | Array of extra volume mounts to make available to operator pod containers                                                                                                                               | `[]`          |
| `global.extraVolumeMounts.injector`           | Array of extra volume mounts to make available to sidecar injector pod containers                                                                                                                       | `[]`          |
| `global.extraVolumeMounts.scheduler`          | Array of extra volume mounts to make available to scheduler pod containers                                                                                                                              | `[]`          |
| `global.extraContainers.sentry` | Array of extra containers to add to sentry pods | `[]` |
| `global.extraContainers.placement` | Array of extra containers to add to placement pods | `[]` |
| `global.extraContainers.operator` | Array of extra containers to add to operator pods | `[]` |
| `global.extraContainers.injector` | Array of extra containers to add to sidecar injector pods | `[]` |
| `global.extraContainers.scheduler` | Array of extra containers to add to scheduler pods | `[]` |
| `global.initContainers.sentry` | Array of init containers to add to sentry pods | `[]` |
| `global.initContainers.placement` | Array of init containers to add to placement pods | `[]` |
| `global.initContainers.operator` | Array of init containers to add to operator pods | `[]` |
| `global.initContainers.injector` | Array of init containers to add to sidecar injector pods | `[]` |
| `global.initContainers.scheduler` | Array of init containers to add to scheduler pods | `[]` |
| `global.dnsSuffix`                            | Kubernetes DNS suffix                                                                                                                                                                                   | `.cluster.local`        |
| `global.daprControlPlaneOs`                   | Operating System for Dapr control plane                                                                                                                                                                 | `linux`                 |
| `global.daprControlPlaneArch`                 | CPU Architecture for Dapr control plane. If empty, the pods can run on nodes of any architecture.                                                                                                                                                                 | `""` |
| `global.nodeSelector`                         | Pods will be scheduled onto a node node whose labels match the nodeSelector                                                                                                                             | `{}`         |
| `global.tolerations`                          | Pods will be allowed to schedule onto a node whose taints match the tolerations                                                                                                                         | `[]`         |
| `global.labels`                               | Custom pod labels                                                                                                                                                                                       | `{}`         |
| `global.k8sLabels`                            | Custom metadata labels. Each value is rendered as a Helm template. Your labels are merged with the default `app.kubernetes.io/*` labels.                                                                                                                                                                                  | See `values.yaml` |
| `global.issuerFilenames.ca`                   | Custom name of the file containing the root CA certificate inside the container. If you set one of the `global.issuerFilenames` values, set all three.                                                                                                                         | `ca.crt`     |
| `global.issuerFilenames.cert`                 | Custom name of the file containing the leaf certificate inside the container                                                                                                                            | `issuer.crt` |
| `global.issuerFilenames.key`                  | Custom name of the file containing the leaf certificate's key inside the container                                                                                                                      | `issuer.key` |
| `global.actors.enabled`                       | Enables the Dapr actors building block. When "false", the Dapr Placement service is not installed, and attempting to use Dapr actors will fail.                                                         | `true` |
| `global.actors.serviceName`                   | Name of the service that provides actor placement services.                                                                                                                                             | `placement` |
| `global.reminders.serviceName`                | Name of the service that provides reminders functionality. If empty (the default), uses the built-in reminders capabilities in Dapr sidecars.                                                           | |
| `global.seccompProfile`                       | SeccompProfile for Dapr control plane services                                                                                                                                                          | `""` |
| `global.rbac.namespaced`                      | Removes cluster wide permissions where applicable                                                                                                                                                       | `false` |
| `global.argoRolloutServiceReconciler.enabled` | Enable the service reconciler for Dapr-enabled Argo Rollouts                                                                                                                                            | `false`                 |
| `global.operator.watchdogCanPatchPodLabels` | Allows the operator watchdog to add the label `dapr.io/watchdog-patched` to the pods that have a Dapr sidecar. The watchdog runs only when `dapr_operator.watchInterval` is not `0`. When `global.rbac.namespaced` is `true`, the chart does not give the operator the permission to patch pods. | `false` |
| `global.priorityClassName`                    | Adds `priorityClassName` to Dapr pods                                                                                                                                                                   | `""`                    |
| `global.scheduler.enabled`                    | Enables the Dapr Scheduler service, which enables the following building blocks: Jobs API, and for both Actors and Workflows APIs to scale. When "false", the Dapr Scheduler service is not installed, and attempting to schedule jobs in Dapr will fail. Additionally, actors and workflows will be limited in scale. | `true` |
| `global.scheduler.placement.enabled`          | Serves actor placement from the Scheduler service instead of the standalone placement service. When "true", the placement StatefulSet is not deployed. Toggling in either direction requires no sidecar restarts. Enable only once every sidecar runs a Dapr version which supports it. | `false` |

### Dapr Operator options:
| Parameter                                  | Description                                                                                                                                                                                   | Default     |
|--------------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------|
| `dapr_operator.replicaCount`               | Number of replicas                                                                                                                                                                            | `1`         |
| `dapr_operator.logLevel`                   | Log level                                                                                                                                                                                     | `info`      |
| `dapr_operator.watchInterval`              | Interval for polling pods' state (e.g. `2m`). Set to `0` to disable, or `once` to only run once when the operator starts                                                                      | `0`         |
| `dapr_operator.maxPodRestartsPerMinute`    | Maximum number of pods in an invalid state that can be restarted per minute                                                                                                                   | `20`        |
| `dapr_operator.image.name`                 | Docker image name (`global.registry/dapr_operator.image.name`)                                                                                                                                | `operator`  |
| `dapr_operator.runAsNonRoot`               | Boolean value for `securityContext.runAsNonRoot`. You may have to set this to `false` when running in Minikube                                                                                | `true`      |
| `dapr_operator.resources`                  | Value of `resources` attribute. Can be used to set memory/cpu resources/limits. See the section "Resource configuration" above. Defaults to empty                                             | `{}`        |
| `dapr_operator.debug.enabled`              | Boolean value for enabling debug mode                                                                                                                                                         | `false` |
| `dapr_operator.serviceReconciler.enabled`  | If false, disables the reconciler that creates Services for Dapr-enabled Deployments and StatefulSets.<br>Note: disabling this reconciler could prevent Dapr service invocation from working. | `true`      |
| `dapr_operator.watchNamespace`             | The namespace to watch for annotated Dapr resources in                                                                                                                                        | `""`        |
| `dapr_operator.deploymentAnnotations`      | Custom annotations for Dapr Operator Deployment                                                                                                                                               | `{}`        |
| `dapr_operator.apiService.annotations`     | Custom annotations for "dapr-api" Service resource                                                                                                                                       | `{}`        |
| `dapr_operator.apiService.type`            | Type for "dapr-api" Service resource (e.g. `ClusterIP`, `LoadBalancer`, etc)                                                                                                             | `ClusterIP` |
| `dapr_operator.webhookService.annotations` | Custom annotations for "dapr-webhook" Service resource                                                                                                                                        | `{}`        |
| `dapr_operator.webhookService.type`        | Type for "dapr-webhook" Service resource (e.g. `ClusterIP`, `LoadBalancer`, etc)                                                                                                              | `ClusterIP` |
| `dapr_operator.ports.port` | Port of the "dapr-api" Service. Keep the default: the injected sidecars always connect to port `443`. | `443` |
| `dapr_operator.ports.targetPort` | Container port that the "dapr-api" Service sends traffic to. Keep the default: the operator always listens on port `6500`. | `6500` |
| `dapr_operator.extraEnvVars`               | Map of (name, value) tuples to use as extra environment variables (e.g. `my-env-var: "my-val"`, etc)                                                                                          | `{}`        |

### Dapr Placement options:
| Parameter | Description | Default |
|---|---|---|
| `dapr_placement.ha`| If set to true, deploys the Placement service with 3 nodes regardless of the value of `global.ha.enabled` | `false` |
| `dapr_placement.replicationFactor` | Number of consistent hashing virtual node | `100`|
| `dapr_placement.logLevel` | Service Log level | `info`|
| `dapr_placement.image.name`                    | Service docker image name (`global.registry/dapr_placement.image.name`)                                                                                                   | `placement`                  |
| `dapr_placement.cluster.forceInMemoryLog`      | Use in-memory log store and disable volume attach when HA is true                                                                                                         | `false`                 |
| `dapr_placement.cluster.logStorePath`          | Mount path for persistent volume for log store in unix-like system when HA is true                                                                                        | `/var/run/dapr/raft-log` |
| `dapr_placement.cluster.logStoreWinPath`       | Mount path for persistent volume for log store in windows when HA is true                                                                                                 | `C:\\raft-log`          |
| `dapr_placement.volumeclaims.storageSize`      | Attached volume size | `1Gi` |
| `dapr_placement.volumeclaims.storageClassName` | Storage class name  ||
| `dapr_placement.maxActorApiLevel` | **Deprecated.** Sets the `max-api-level` flag. The Placement service accepts this flag but ignores its value. | `10` |
| `dapr_placement.minActorApiLevel` | **Deprecated.** Sets the `min-api-level` flag. The Placement service accepts this flag but ignores its value. | `0` |
| `dapr_placement.scaleZero` | If true, the StatefulSet is deployed with a zero scale, regardless of the values of `global.ha.enabled` or `dapr_placement.ha` | `false` |
| `dapr_placement.runAsNonRoot`                  | Boolean value for `securityContext.runAsNonRoot`. You may have to set this to `false` when running in Minikube | `true`                 |
| `dapr_placement.fsGroup` | Integer value for `fsGroup`. Useful for adding the Placement process to the file system group that can write to the mounted database volume. | `65532` |
| `dapr_placement.resources`                     | Value of `resources` attribute. Can be used to set memory/cpu resources/limits. See the section "Resource configuration" above. Defaults to empty                         | `{}`                    |
| `dapr_placement.debug.enabled`                 | Boolean value for enabling debug mode                                                                                                                                     | `false` |
| `dapr_placement.metadataEnabled`               | Boolean value for enabling placement tables metadata HTTP API                                                                                                             | `false`                 |
| `dapr_placement.statefulsetAnnotations`         | Custom annotations for Dapr Placement Statefulset                                                                                                                         | `{}`    |
| `dapr_placement.service.annotations` | Custom annotations for "dapr-placement-server" Service resource | `{}` |
| `dapr_placement.ports.apiPort` | API port of the container and of the "dapr-placement-server" Service. Keep the default: the Placement service always listens on port `50005`, and the injected sidecars always connect to it. | `50005` |
| `dapr_placement.ports.raftRPCPort` | Port for the Raft traffic between the Placement replicas. | `8201` |
| `dapr_placement.extraEnvVars` | Dictionary (key: value pairs) to use as extra environment variables in the Placement container (e.g. `my-env-var: "my-val"`, etc) | `{}` |
| `dapr_placement.keepAliveTime` | Sets the interval at which the placement service sends keepalive pings to daprd on the gRPC stream to check if the connection is still alive. Lower values will lead to shorter actor rebalancing time in case of pod loss/restart, but higher network traffic during normal operation. Accepts values between `1s` and `10s`. <br> [Мore info](https://grpc.io/docs/guides/keepalive/) on gRPC keepalive | `2s` |
| `dapr_placement.keepAliveTimeout` | Sets the timeout period for daprd to respond to the placement service's keepalive pings before the placement service closes the connection. Lower values will lead to shorter actor rebalancing time in case of pod loss/restart, but higher network traffic during normal operation. Accepts values between `1s` and `10s`. <br> [Мore info](https://grpc.io/docs/guides/keepalive/) on gRPC keepalive | `3s` |
| `dapr_placement.disseminateTimeout` | Sets the period of time in which a dissemination is considered failed if not completed. Any daprds which have not responded within this time will be considered non-responsive and kicked. Higher values will increase the grace period to complete dissemination in case of network issues, but reduce the chance of skipping daprds which are slow to respond. | `8s` |
| `dapr_placement.disseminateCoalesceWindow` | If `>0`, after a dissemination round completes, defer the next round by this window so additional host registers/disconnects arriving inside the window collapse into a single follow-up round. The first event in an idle (REPORT) state still fires immediately, so cold-starts and isolated churn stay responsive. Default `0` disables coalescing and is the right choice for most clusters. Set to `100ms`-`250ms` only if you observe round thrashing during bulk events (eg. 100+ replica scale-ups or rolling restarts), where it collapses what would otherwise be O(N) follow-up rounds into O(1). | `0s` |


### Dapr RBAC options:
| Parameter | Description | Default |
|---|---|---|
| `dapr_rbac.secretReader.enabled`          | Deploys a default secret reader Role and RoleBinding                    | `true`                  |
| `dapr_rbac.secretReader.namespace`        | Namespace for the default secret reader                                 | `default`               |
| `dapr_rbac.serviceAccount.injector.annotations` | Custom annotations for the "dapr-injector" ServiceAccount | `{}` |
| `dapr_rbac.serviceAccount.operator.annotations` | Custom annotations for the "dapr-operator" ServiceAccount | `{}` |
| `dapr_rbac.serviceAccount.placement.annotations` | Custom annotations for the "dapr-placement" ServiceAccount | `{}` |
| `dapr_rbac.serviceAccount.scheduler.annotations` | Custom annotations for the "dapr-scheduler" ServiceAccount | `{}` |
| `dapr_rbac.serviceAccount.sentry.annotations` | Custom annotations for the "dapr-sentry" ServiceAccount | `{}` |

### Dapr Scheduler options:
| Parameter                                     | Description                                                                                                                                                                                                                                                                                                                                          | Default                                    |
|-----------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|--------------------------------------------|
| `dapr_scheduler.logLevel`                     | Service Log level                                                                                                                                                                                                                                                                                                                                    | `info`                                     |
| `dapr_scheduler.image.name`                   | Service docker image name (`global.registry/dapr_scheduler.image.name`)                                                                                                                                                                                                                                                                              | `scheduler`                                |
| `dapr_scheduler.cluster.etcdDataDirPath`      | Mount path for persistent volume for log store in unix-like system                                                                                                                                                                                                                                                                                   | `/var/run/data/dapr-scheduler` |
| `dapr_scheduler.cluster.etcdDataDirWinPath`   | Mount path for persistent volume for log store in windows                                                                                                                                                                                                                                                                                            | `C:\\dapr-scheduler` |
| `dapr_scheduler.cluster.inMemoryStorage`      | When `dapr_scheduler.cluster.inMemoryStorage` is set to `true`, sets the Scheduler data directory volume to an ephermeral in-memory mount rather than a persistent volume claim. Note that this results in complete **data loss** of job data in Scheduler on restarts. | `false`                                    |
| `dapr_scheduler.cluster.storageClassName`     | When set, uses this class to provision the database storage volume.                                                                                                                                                                                                                                                                                  |                                            |
| `dapr_scheduler.cluster.storageSize`          | Default PVC size requested for the scheduler StatefulSet on a fresh install. On an upgrade, the chart detects the live StatefulSet via `lookup` and pins this to the existing PVC size, because `StatefulSet.spec.volumeClaimTemplates` is immutable in Kubernetes - changing it would cause the upgrade to fail. To grow an existing PVC, expand it directly on the cluster. | `16Gi`                                     |
| `dapr_scheduler.securityContext.runAsNonRoot` | Boolean value for `securityContext.runAsNonRoot`. You may have to set this to `false` when running in Minikube                                                                                                                                                                                                                                       | `true`                                     |
| `dapr_scheduler.securityContext.fsGroup`      | Integer value for `securityContext.fsGroup`. Adds the Scheduler process to the file system group that owns the mounted database volume, which block volumes (e.g. AWS EBS) require for a non-root process to write. Set it to `null` on platforms that assign an fsGroup themselves from a namespace range (e.g. OpenShift) so none is rendered.        | `65532`                                    |
| `dapr_scheduler.resources`                    | Value of `resources` attribute. Can be used to set memory/cpu resources/limits. See the section "Resource configuration" above. Defaults to empty                                                                                                                                                                                                    | `{}`                                       |
| `dapr_scheduler.debug.enabled`                | Boolean value for enabling debug mode                                                                                                                                                                                                                                                                                                                | `false` |
| `dapr_scheduler.statefulsetAnnotations`       | Custom annotations for Dapr Scheduler Statefulset                                                                                                                                                                                                                                                                                                    | `{}`                                       |
| `dapr_scheduler.service.annotations`          | Custom annotations for "dapr-scheduler-server" Service resource                                                                                                                                                                                                                                                                                      | `{}`                                       |
| `dapr_scheduler.ports.etcdGRPCClientPort` | etcd client port of the container and of the Scheduler Services. Keep the default: the embedded etcd always uses port `2379`. | `2379` |
| `dapr_scheduler.ports.etcdGRPCPeerPort` | etcd peer port of the container and of the Scheduler Services. Keep the default: the Scheduler replicas always connect to each other on port `2380`. | `2380` |
| `dapr_scheduler.extraEnvVars`                 | Dictionary (key: value pairs) to use as extra environment variables in the Scheduler container (e.g. `my-env-var: "my-val"`, etc)                                                                                                                                                                                                            | `{}`                                       |
| `dapr_scheduler.etcdEmbed` | If `true`, each Scheduler replica runs an embedded etcd. If `false`, the Scheduler connects to the external etcd cluster in `dapr_scheduler.etcdClientEndpoints`. | `true` |
| `dapr_scheduler.etcdClientEndpoints` | List of client endpoints of the external etcd cluster. Required when `dapr_scheduler.etcdEmbed` is `false`. The Scheduler does not start if you set this value while `dapr_scheduler.etcdEmbed` is `true`. | `[]` |
| `dapr_scheduler.etcdClientUsername` | Username for the external etcd cluster. The Scheduler does not start if you set this value while `dapr_scheduler.etcdEmbed` is `true`. | `""` |
| `dapr_scheduler.etcdClientPassword` | Password for the external etcd cluster. The chart writes it in clear text in the container arguments of the "dapr-scheduler-server" StatefulSet. The Scheduler does not start if you set this value while `dapr_scheduler.etcdEmbed` is `true`. | `""` |
| `dapr_scheduler.etcdSpaceQuota`               | Space quota for etcd                                                                                                                                                                                                                                                                                                                                 | `9.2E`                                     |
| `dapr_scheduler.etcdCompactionMode`           | Compaction mode for etcd. Can be 'periodic' or 'revision'. Tuned for high write/watch workloads (workflows): bounded MVCC history is more predictable than wall-clock retention, and keeps watch-from-revision replays cheap.                                                                                                                         | `revision`                                 |
| `dapr_scheduler.etcdCompactionRetention`      | Compaction retention for etcd. Time string (e.g. `10m`) when `etcdCompactionMode=periodic`; number of revisions when `etcdCompactionMode=revision`. Every revision keeps the payload of the job it wrote, so the retention bounds the database size.                                                                                                  | `10000`                                    |
| `dapr_scheduler.etcdSnapshotCount`            | Number of committed transactions to trigger a snapshot to disk. Raised from etcd's 10k default for high-write workloads (workflows) to reduce snapshot/WAL-truncation overhead.                                                                                                                                                                      | `100000`                                   |
| `dapr_scheduler.etcdMaxSnapshots`             | Maximum number of snapshot files to retain (0 is unlimited)                                                                                                                                                                                                                                                                                          | `10`                                       |
| `dapr_scheduler.etcdMaxWals`                  | Maximum number of write-ahead logs to retain (0 is unlimited)                                                                                                                                                                                                                                                                                        | `10`                                       |
| `dapr_scheduler.etcdBackendBatchLimit`        | Maximum operations before committing the backend transaction. Matches etcd's default; lowering it increases fsync frequency at the cost of write throughput.                                                                                                                                                                                         | `10000`                                    |
| `dapr_scheduler.etcdBackendBatchInterval`     | Maximum time before committing the backend transaction. Matches etcd's default; lowering it shrinks the post-crash data-loss window at the cost of write throughput.                                                                                                                                                                                 | `100ms`                                    |
| `dapr_scheduler.etcdMaxTxnOps`                | Maximum number of operations permitted in a single etcd transaction. Workflow fan-out can batch many puts/deletes into one txn, so this is raised well above etcd's default of 128.                                                                                                                                                                  | `10000`                                    |
| `dapr_scheduler.etcdDefragThresholdMB`        | Minimum number of megabytes needed to be freed for etcd to consider running defrag during bootstrap. Needs to be set to non-zero value to take effect                                                                                                                                                                                                | `100`                                      |
| `dapr_scheduler.etcdInitialElectionTickAdvance` | Whether to fast-forward initial election ticks on boot for faster election. When it is true, then local member fast-forwards election ticks to speed up “initial” leader election trigger. This benefits the case of larger election ticks. Disabling this would slow down initial bootstrap process for cross datacenter deployments. Make your own tradeoffs by configuring this flag at the cost of slow initial bootstrap.| `false`                                      |
| `dapr_scheduler.etcdMetrics`                  | Level of detail for exported metrics, specify ’extensive’ to include histogram metrics                                                                                                                                                                                                                                                               | `basic`                                    |
| `dapr_scheduler.workers`                      | Number of workers (Go routines) active to push job triggers to dapr runtimes.                                                                                                                                                                                                                                                                        | `2048`                                     |
| `dapr_scheduler.overrideBroadcastHostPort`    | When set, overrides the host:port that the scheduler broadcasts to clients. Useful when running external daprd instances that connect through a TLS gateway, where the gateway address (rather than the pod IP) must be advertised so that clients route through the gateway and receive correct SNI-based TLS routing. Unset by default.             | `""`                                       |


### Dapr Sentry options:
| Parameter | Description | Default |
|---|---|---|
| `dapr_sentry.replicaCount`          | Number of replicas                                                                                                                                      | `1`                     |
| `dapr_sentry.logLevel`              | Log level                                                                                                                                               | `info`                  |
| `dapr_sentry.image.name`            | Docker image name (`global.registry/dapr_sentry.image.name`)                                                                                            | `sentry`                  |
| `dapr_sentry.tls.issuer.certPEM`    | Issuer Certificate cert                                                                                                                                 | `""`                    |
| `dapr_sentry.tls.issuer.keyPEM`     | Issuer Private Key cert                                                                                                                                 | `""`                    |
| `dapr_sentry.tls.root.certPEM`      | Root Certificate cert                                                                                                                                   | `""`                    |
| `dapr_sentry.tls.keyAlgorithm`      | Algorithm of the root and issuer keys Sentry generates when no CA exists yet: `ed25519`, `ecdsa-p256`, `ecdsa-p384`, `rsa-2048`, `rsa-3072`, `rsa-4096`, `mldsa65` or `mldsa87`. Has no effect on an existing CA. The ML-DSA values are not verified on Kubernetes: the API server must accept ML-DSA certificate chains to call the injector and operator webhooks, and if it does not, the injector webhook's default `failurePolicy` of `Ignore` means pods are created without a Dapr sidecar and no error is shown. Empty uses the Sentry default (`ecdsa-p384`) | `""`                    |
| `dapr_sentry.jwt.enabled` | Lets Sentry issue JWT tokens. If there is no JWT signing key yet, Sentry generates one. | `false` |
| `dapr_sentry.jwt.keyFilename` | File of the JWT signing key. Must be an absolute path in a directory that exists in the container, for example `/var/run/secrets/dapr.io/credentials/<name>`. If the directory does not exist, Sentry does not start. Sentry ignores a relative name and uses the default. In `kubernetes` mode, Sentry reads the entry with the same base name from the `dapr-trust-bundle` Secret. Empty uses `jwt.key`. | `""` |
| `dapr_sentry.jwt.jwksFilename` | File of the JSON Web Key Set (JWKS). Must be an absolute path in a directory that exists in the container, for example `/var/run/secrets/dapr.io/credentials/<name>`. If the directory does not exist, Sentry does not start. Sentry ignores a relative name and uses the default. In `kubernetes` mode, Sentry reads the entry with the same base name from the `dapr-trust-bundle` Secret. Empty uses `jwks.json`. | `""` |
| `dapr_sentry.jwt.issuer` | Issuer (`iss` claim) of the JWT tokens. If empty, the tokens have no issuer. | `""` |
| `dapr_sentry.jwt.signingAlgorithm` | Algorithm that signs the JWT tokens: `RS256`, `RS384`, `RS512`, `PS256`, `PS384`, `PS512`, `ES256`, `ES384` or `ES512`. It must match the type of the signing key. The key that Sentry generates is an RSA key. Empty uses `RS256`. | `""` |
| `dapr_sentry.jwt.keyID` | Key ID (`kid`) of the JWT signing key. It must match the key in the JWKS. Empty uses the base64-encoded SHA-256 thumbprint of the key. | `""` |
| `dapr_sentry.oidc.enabled` | Starts an HTTP server with the OIDC discovery document and the JWKS, and adds an `oidc` port to the "dapr-sentry" Service. Needs `dapr_sentry.jwt.enabled` set to `true`, or the server does not start. | `false` |
| `dapr_sentry.oidc.server.port` | `oidc` port of the "dapr-sentry" Service. In the container, the server always listens on port `9080`. | `9080` |
| `dapr_sentry.oidc.jwksURI` | URI of the JWKS in the discovery document. Set it when clients use a different address than the address of the Sentry server. | `""` |
| `dapr_sentry.oidc.pathPrefix` | Path prefix of the OIDC HTTP endpoints | `""` |
| `dapr_sentry.oidc.allowedHosts` | List of hosts that the OIDC HTTP server accepts requests for. If empty, it accepts requests for any host. | `[]` |
| `dapr_sentry.oidc.tls.enabled` | Serves the OIDC HTTP endpoints with TLS. When it is `true`, `certFile` and `keyFile` are required. To serve without TLS, set it to `false` and leave `certFile` and `keyFile` empty. If they are set, Sentry uses TLS. | `true` |
| `dapr_sentry.oidc.tls.certFile` | Path of the TLS certificate in the Sentry container. Required with TLS. Use `global.extraVolumes.sentry` and `global.extraVolumeMounts.sentry` to mount the file. | `""` |
| `dapr_sentry.oidc.tls.keyFile` | Path of the TLS private key in the Sentry container. Required with TLS. | `""` |
| `dapr_sentry.runAsNonRoot`          | Boolean value for `securityContext.runAsNonRoot`. You may have to set this to `false` when running in Minikube                                          | `true` |
| `dapr_sentry.resources`             | Value of `resources` attribute. Can be used to set memory/cpu resources/limits. See the section "Resource configuration" above. Defaults to empty       | `{}` |
| `dapr_sentry.debug.enabled`         | Boolean value for enabling debug mode                                                                                                                   | `false` |
| `dapr_sentry.deploymentAnnotations` | Custom annotations for Dapr Sentry Deployment                                                                                                           | `{}`    |
| `dapr_sentry.service.annotations`   | Custom annotations for "dapr-sentry" Service resource | `{}` |
| `dapr_sentry.service.type`          | Type for "dapr-sentry" Service resource (e.g. `ClusterIP`, `LoadBalancer`, etc) | `ClusterIP` |
| `dapr_sentry.ports.port` | Port of the "dapr-sentry" Service. Keep the default: the injected sidecars always connect to port `443`. | `443` |
| `dapr_sentry.ports.targetPort` | Container port that the "dapr-sentry" Service sends traffic to. Keep the default: Sentry always listens on port `50001`. | `50001` |
| `dapr_sentry.mode` | Runtime mode of Sentry: `kubernetes` or `standalone`. Keep the default on Kubernetes. | `kubernetes` |
| `dapr_sentry.extraArgs`             | List of additional command-line args appended to the sentry container (for flags not exposed as dedicated values) | `[]` |
| `dapr_sentry.extraEnvVars`          | Map of (name, value) tuples to use as extra environment variables (e.g. `my-env-var: "my-val"`, etc)                                                     | `{}`        |

### Dapr Sidecar Injector options:
| Parameter                                                 | Description                                                                                                                                                                                                                                                                                                                                                                                                                                                            | Default                                                                                                                                                                                                                   |
|-----------------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `dapr_sidecar_injector.enabled`                           | Enable the sidecar injector                                                                                                                                                                                                                                                                                                                                                                                                                                            | `true`                                                                                                                                                                                                                    |
| `dapr_sidecar_injector.sidecarImagePullPolicy`            | Dapr sidecar image pull policy                                                                                                                                                                                                                                                                                                                                                                                                                                         | `IfNotPresent`                                                                                                                                                                                                            |
| `dapr_sidecar_injector.replicaCount`                      | Number of replicas                                                                                                                                                                                                                                                                                                                                                                                                                                                     | `1`                                                                                                                                                                                                                       |
| `dapr_sidecar_injector.logLevel`                          | Log level                                                                                                                                                                                                                                                                                                                                                                                                                                                              | `info`                                                                                                                                                                                                                    |
| `dapr_sidecar_injector.image.name`                        | Docker image name for Dapr runtime sidecar to inject into an application (`global.registry/dapr_sidecar_injector.image.name`)                                                                                                                                                                                                                                                                                                                                          | `daprd`                                                                                                                                                                                                                   |
| `dapr_sidecar_injector.injectorImage.name`                | Docker image name for sidecar injector service (`global.registry/dapr_sidecar_injector.injectorImage.name`)                                                                                                                                                                                                                                                                                                                                                            | `injector`                                                                                                                                                                                                                |
| `dapr_sidecar_injector.webhookFailurePolicy`              | Failure policy for the sidecar injector                                                                                                                                                                                                                                                                                                                                                                                                                                | `Ignore`                                                                                                                                                                                                                  |
| `dapr_sidecar_injector.runAsNonRoot`                      | Boolean value for `securityContext.runAsNonRoot` for the Sidecar Injector container itself. You may have to set this to `false` when running in Minikube                                                                                                                                                                                                                                                                                                               | `true`                                                                                                                                                                                                                    |
| `dapr_sidecar_injector.sidecarRunAsNonRoot`               | When this boolean value is true (the default), the injected sidecar containers have `runAsNonRoot: true`. You may have to set this to `false` when running Minikube                                                                                                                                                                                                                                                                                                    | `true`                                                                                                                                                                                                                    |
| `dapr_sidecar_injector.sidecarRunAsUser`                  | When set and larger than 0, sets the User ID as a `securityContext.runAsUser` value of the injected sidecar container.                                                                                                                                                                                                                                                                                                                                                 | ``                                                                                                                                                                                                                        |
| `dapr_sidecar_injector.sidecarRunAsGroup`                 | When set and larger than 0, sets the Group ID as a `securityContext.runAsGroup` value of the injected sidecar container.                                                                                                                                                                                                                                                                                                                                               | ``                                                                                                                                                                                                                        |
| `dapr_sidecar_injector.sidecarReadOnlyRootFilesystem`     | When this boolean value is true (the default), the injected sidecar containers have `readOnlyRootFilesystem: true`                                                                                                                                                                                                                                                                                                                                                     | `true`                                                                                                                                                                                                                    |
| `dapr_sidecar_injector.enableK8sDownwardAPIs`             | When set to true, uses the Kubernetes downward projection APIs to inject certain environmental variables (such as pod IP) into the daprd container.                                                                                                                                                                                                                                                                                                                    | `false` |
| `dapr_sidecar_injector.sidecarDropALLCapabilities`        | When this boolean valus is true, the injected sidecar containers have `securityContext.capabilities.drop: ["ALL"]`                                                                                                                                                                                                                                                                                                                                                     | `false`                                                                                                                                                                                                                   |
| `dapr_sidecar_injector.nativeSidecar` | When set to true, injects daprd as a [native sidecar](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/): an init container with `restartPolicy: Always`. The pod annotation `dapr.io/enable-native-sidecar` overrides this value. | `false` |
| `dapr_sidecar_injector.allowedServiceAccounts`            | Comma-separated list of extra allowed service accounts in `namespace:name` format. Supports glob patterns using Go's [`path.Match`](https://pkg.go.dev/path#Match) syntax: `*` matches any sequence of characters, `?` matches a single character, and `[...]` matches a character class. Examples: `my-ns:my-sa` (exact match), `my-ns:*` (all service accounts in a namespace), `team-*:deploy-*` (prefix matching). | `""` |
| `dapr_sidecar_injector.allowedServiceAccountsPrefixNames` | **Deprecated.** Use `allowedServiceAccounts` with glob patterns instead (e.g., `ns1*:sa2*`). This value still functions but logs a deprecation warning. Comma-separated list of extra allowed service accounts in `namespace:serviceaccount` format with trailing-asterisk prefix matching. | `""`                                                                                                                                                                                                                         |
| `dapr_sidecar_injector.resources`                         | Value of `resources` attribute. Can be used to set memory/cpu resources/limits. See the section "Resource configuration" above. Defaults to empty                                                                                                                                                                                                                                                                                                                      | `{}`                                                                                                                                                                                                                       |
| `dapr_sidecar_injector.debug.enabled`                     | Boolean value for enabling debug mode                                                                                                                                                                                                                                                                                                                                                                                                                                  | `false` |
| `dapr_sidecar_injector.kubeClusterDomain`                 | Domain for this kubernetes cluster. If not set, will auto-detect the cluster domain through the `/etc/resolv.conf` file `search domains` content.                                                                                                                                                                                                                                                                                                                      | `cluster.local`                                                                                                                                                                                                            |
| `dapr_sidecar_injector.ignoreEntrypointTolerations`       | JSON array of Kubernetes tolerations. If pod contains any of these tolerations, it will ignore the Docker image ENTRYPOINT for Dapr sidecar.                                                                                                                                                                                                                                                                                                                           | `[{\"effect\":\"NoSchedule\",\"key\":\"alibabacloud.com/eci\"},{\"effect\":\"NoSchedule\",\"key\":\"azure.com/aci\"},{\"effect\":\"NoSchedule\",\"key\":\"aws\"},{\"effect\":\"NoSchedule\",\"key\":\"huawei.com/cci\"}]` |
| `dapr_sidecar_injector.hostNetwork`                       | Enable hostNetwork mode. This is helpful when working with overlay networks such as Calico CNI and admission webhooks fail                                                                                                                                                                                                                                                                                                                                             | `false`                                                                                                                                                                                                                   |
| `dapr_sidecar_injector.healthzPort`                       | The port used for health checks. Helpful in combination with hostNetwork to avoid port collisions                                                                                                                                                                                                                                                                                                                                                                      | `8080`                                                                                                                                                                                                                    |
| `dapr_sidecar_injector.deploymentAnnotations`             | Custom annotations for Dapr Sidecar Injector Deployment                                                                                                                                                                                                                                                                                                                                                                                                                | `{}`                                                                                                                                                                                                                      |
| `dapr_sidecar_injector.service.annotations`               | Custom annotations for "dapr-sidecar-injector" Service resource                                                                                                                                                                                                                                                                                                                                                                                                        | `{}`                                                                                                                                                                                                                      |
| `dapr_sidecar_injector.service.type`                      | Type for "dapr-sidecar-injector" Service resource (e.g. `ClusterIP`, `LoadBalancer`, etc)                                                                                                                                                                                                                                                                                                                                                                              | `ClusterIP`                                                                                                                                                                                                               |
| `dapr_sidecar_injector.extraEnvVars`                      | Map of (name, value) tuples to use as extra environment variables (e.g. `my-env-var: "my-val"`, etc)                                                                                                                                                                                                                                                                                                                                                                   | `{}`                                                                                                                                                                                                                      |
| `dapr_sidecar_injector.objectSelector`                    | Custom LabelSelector to only target specific pods (e.g. `objectSelector: { matchLabels: { foo: bar } }`)                                                                                                                                                                                                                                                                                                                                                               | `{}`                                                                                                                                                                                                                       |
| `dapr_sidecar_injector.namespaceSelector`                 | Custom LabelSelector to only target pods in specific namespaces (e.g. `matchExpressions: [ { key: kubernetes.io/metadata.name, operator: NotIn, values: [ kube-system ] } ]`)                                                                                                                                                                                                                                                                                          | `{}`                                                                                                                                                                                                                       |

### Dapr Config options:
| Parameter | Description | Default |
|---|---|---|
| `dapr_config.dapr_config_chart_included` | Creates the Dapr system Configuration resource in the release namespace. Sentry does not start without this resource. | `true` |
| `dapr_config.dapr_default_system_config_name` | Name of the Dapr system Configuration resource. Keep the default: the control plane services always read the resource named `daprsystem`. | `daprsystem` |

### Probe and debug options of the services:
These options exist for `dapr_operator`, `dapr_placement`, `dapr_scheduler`, `dapr_sentry` and `dapr_sidecar_injector`. Replace `<service>` with one of these names, for example `dapr_operator.livenessProbe.periodSeconds`.

| Parameter | Description | Default |
|---|---|---|
| `<service>.livenessProbe.initialDelaySeconds` | Seconds before the first liveness probe. Not used when `<service>.debug.enabled` is `true`. | `180` |
| `<service>.livenessProbe.periodSeconds` | Seconds between liveness probes | `10` |
| `<service>.livenessProbe.failureThreshold` | Number of failed liveness probes before Kubernetes restarts the container | `5` |
| `<service>.readinessProbe.initialDelaySeconds` | Seconds before the first readiness probe. Not used when `<service>.debug.enabled` is `true`. | `1` |
| `<service>.readinessProbe.periodSeconds` | Seconds between readiness probes | `1` |
| `<service>.readinessProbe.failureThreshold` | Number of failed readiness probes before the pod is marked as not ready | `3` |
| `<service>.debug.port` | Port of the Delve debugger when `<service>.debug.enabled` is `true` | `40000` |
| `<service>.debug.initialDelaySeconds` | Seconds before the first liveness and readiness probes when `<service>.debug.enabled` is `true` | `30000` |

## Example of highly available configuration of the control plane

This command creates three replicas of each control plane pod for an HA deployment in the dapr-system namespace:

```
helm install dapr dapr/dapr --namespace dapr-system --create-namespace --set global.ha.enabled=true --wait
```

## Example of installing edge version of Dapr

This command deploys the latest `edge` version of Dapr to `dapr-system` namespace. This is useful if you want to deploy the latest version of Dapr to test a feature or some capability in your Kubernetes cluster.

```
helm install dapr dapr/dapr --namespace dapr-system --create-namespace --set-string global.tag=edge --wait
```

## Example of installing dapr on Minikube
Configure a values file with these options:
```yaml
dapr_placement:
  runAsNonRoot: false
  logLevel: DEBUG
dapr_operator:
  runAsNonRoot: false
  logLevel: DEBUG
dapr_sentry:
  runAsNonRoot: false
  logLevel: DEBUG
dapr_sidecar_injector:
  runAsNonRoot: false
  logLevel: DEBUG
global:
  logAsJson: true
```

Install dapr:
```bash
helm install dapr dapr/dapr --namespace dapr-system --create-namespace --values values.yml --wait
```

## Example of debugging dapr
Rebuild dapr binaries and docker images:
```bash
make release GOOS=linux GOARCH=amd64 DEBUG=1
export DAPR_TAG=dev
export DAPR_REGISTRY=<your docker.io id>
docker login
make docker-push DEBUG=1
```
Take dapr_operator as an example, configure the corresponding `debug.enabled` option in a value file:
```yaml
global:
   registry: docker.io/<your docker.io id>
   tag: "dev-linux-amd64"
dapr_operator:
  debug:
    enabled: true
```

Step into dapr project, and install dapr:
```bash
helm install dapr charts/dapr --namespace dapr-system --values values.yml --wait
```

Find the target dapr-operator pod:
```bash
kubectl get pods -n dapr-system -o wide
```

Port forward the debugging port so that it's visible to your IDE:
```bash
kubectl port-forward dapr-operator-5c99475ffc-m9z9f 40000:40000 -n dapr-system
```
## Example of using nodeSelector option
```bash
helm install dapr dapr/dapr --namespace dapr-system --create-namespace --set global.nodeSelector.myLabel=myValue --wait
```
