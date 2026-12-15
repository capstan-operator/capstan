# Deployment

- [Introduction](#introduction)
- [Building the manifests](#building-the-manifests)
    - [What build writes](#what-build-writes)
    - [Choosing the namespace and the Service](#choosing-the-namespace-and-the-service)
    - [Watching one namespace](#watching-one-namespace)
    - [Adding permissions](#adding-permissions)
- [Building the image](#building-the-image)
- [What your Deployment must match](#what-your-deployment-must-match)
    - [Ports and probes](#ports-and-probes)
    - [Replicas](#replicas)
    - [Environment variables](#environment-variables)
- [The manifests build writes](#the-manifests-build-writes)
    - [Patching the manifests](#patching-the-manifests)
- [Installing the operator](#installing-the-operator)
- [Upgrading the CRDs](#upgrading-the-crds)
- [Testing the manifests](#testing-the-manifests)

<a name="introduction"></a>
## Introduction

To run your operator in a cluster you need four things: the CRDs, the RBAC rules, an image, and a Deployment that runs it. The framework writes the CRDs, the RBAC rules and the Deployment from your Go code. The starter gives you the image recipe.

The framework ships no chart. Your cluster, your registry and your policies differ too much for one chart. When the Deployment that `build` writes is not right for you, patch it with kustomize. See [The manifests build writes](#the-manifests-build-writes).

<a name="building-the-manifests"></a>
## Building the manifests

`capstan build` reads your kinds, your rules and your webhooks, and writes the files a cluster needs:

```shell
capstan build --out=deploy
```

`--out` defaults to `deploy`. Git ignores that folder, so generate it in your pipeline and do not commit it.

<a name="what-build-writes"></a>
### What build writes

| Path | Holds |
|---|---|
| `deploy/crds/` | One CRD for each kind, with every version, the schema and the printer columns |
| `deploy/rbac/role.yaml` | The ClusterRole of the operator, built from the kinds it reads, owns and patches |
| `deploy/operator/` | The ServiceAccount, the bindings, the webhook Service and the Deployment that run the operator. See [The manifests build writes](#the-manifests-build-writes) |
| `deploy/rbac/member-role.yaml` | The ClusterRole to apply in each member cluster, when a controller declares `Members` |
| `deploy/webhooks/` | The validating and mutating webhook configurations, when you have webhooks. Each rule lists the operations of its handlers, and a webhook with `OnDelete` declares `sideEffects: NoneOnDryRun` |
| `deploy/settings/` | One object for each settings kind, so an admin has something to edit |
| `api/<version>/schema.json` | The schema of each version, which the next build compares against |

The command first compares each schema with `schema.json`. It fails and writes nothing when a field is removed, renamed or changes type in a released version. See [API Versions](versions.md).

An operator with webhooks or a second version also gets a Role named `<name>-webhooks` in its namespace. It lets the operator write its own certificate Secret. You do not create certificates. The operator makes a CA, serves the webhooks with it and puts it in the configurations.

> [!WARNING]
> Never edit a file in `deploy/` by hand. Patch the files with kustomize. The next `capstan build` deletes the folders it owns and writes them again.

<a name="choosing-the-namespace-and-the-service"></a>
### Choosing the namespace and the Service

Both default to `Options.Name`. The CRDs and the webhook configurations call the Service in that namespace. Change them with flags:

```shell
capstan build --out=deploy --service=tunnel-webhooks --namespace=tunnel-system
```

The Deployment that `build` writes sets `WEBHOOK_SERVICE` and `POD_NAMESPACE` for you. See [Environment variables](#environment-variables).

<a name="watching-one-namespace"></a>
### Watching one namespace

By default the operator watches every namespace and gets a ClusterRole. For one namespace, pass `--watch-namespace`:

```shell
capstan build --out=deploy --watch-namespace=db
```

The command writes a Role in `db` instead of a ClusterRole, and a Role for leader election in the operator namespace. The Deployment sets `WATCH_NAMESPACE=db`. The flag fails when a controller reconciles a cluster-scoped kind.

<a name="adding-permissions"></a>
### Adding permissions

`build` derives the rules from the kinds you read, own and patch. It never guesses more. Some calls need a rule that no kind implies. An operator that creates a `RoleBinding` to a `ClusterRole` must hold `bind` on that role, or Kubernetes refuses it with `attempting to grant RBAC permissions not currently held`.

List the extra rules in `Options.Permissions`, as `rbacv1.PolicyRule` values:

```go
func Options() operator.Options {
	return operator.Options{
		Name:  "team-operator",
		Group: "platform.acme.io",

		Permissions: []rbacv1.PolicyRule{{
			APIGroups:     []string{"rbac.authorization.k8s.io"},
			Resources:     []string{"clusterroles"},
			ResourceNames: []string{"edit"},
			Verbs:         []string{"bind"},
		}},

		Controllers: controllers.Controllers,
	}
}
```

`build` appends the rules to the ClusterRole in `deploy/rbac/role.yaml`. With `--watch-namespace`, it appends them to the Role in the watched namespace, so a rule there applies in that namespace only.

`build` fails for a rule with no verbs, for a rule with neither `resources` nor `nonResourceURLs`, for a rule with `resources` and no `apiGroups`, and for a rule that has both `resources` and `nonResourceURLs`. With `--watch-namespace`, it also fails for a rule with `nonResourceURLs`, because a Role cannot hold it.

<a name="building-the-image"></a>
## Building the image

The starter holds a `Dockerfile`. It builds a static binary and copies it into a `distroless` image that runs as a non-root user. The entry point is `/operator run`:

```shell
docker build -t ghcr.io/acme/tunnel-operator:1.0.0 .
```

Push the image to your registry. On a kind cluster, `kind load docker-image` makes the image available without a registry.

<a name="what-your-deployment-must-match"></a>
## What your Deployment must match

`capstan about` prints what the binary expects. The Deployment that `build` writes agrees with it. Read this section when you patch the Deployment or write your own:

```shell
capstan about
```

<a name="ports-and-probes"></a>
### Ports and probes

| Port | Default | Serves |
|---|---|---|
| Metrics | 8080 | Prometheus metrics |
| Health | 8081 | `/healthz` and `/readyz` |
| Debug | 8082 | `/debug/explain`, on `127.0.0.1` only, so a port forward reaches it and the pod network does not. `capstan about` lists it |
| Webhook | 9443 | The webhooks, only when the operator has any |

Point the liveness probe at `/healthz` and the readiness probe at `/readyz`, both on the health port. Name the ports in the container, so a probe and a Service refer to a name and not a number. The flags of `capstan run` change the numbers. See [Configuration](configuration.md#ports).

The webhook configurations call the Service on port 443. `build` writes it, and sends it to the `webhook` port of the container. It selects the pods with their label:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: tunnel-operator
spec:
  selector:
    app.kubernetes.io/name: tunnel-operator
  ports:
    - name: webhook
      port: 443
      targetPort: webhook
```

<a name="replicas"></a>
### Replicas

Run one replica when the operator has no webhook and no second API version. Run two or more when it has either one. With one replica, a restart takes the webhooks away until the new pod is ready. `capstan about` shows `2 or more` in that case.

The framework does not check the count. The Deployment sets it, and `build` writes the right count. In a cluster, leader election is on, so one replica reconciles, and the others wait to take over.

<a name="environment-variables"></a>
### Environment variables

| Variable | Set it when |
|---|---|
| `POD_NAMESPACE` | The operator has webhooks or declares `Members`. Use the field reference `metadata.namespace`. Without it, the operator reads the namespace of its service account |
| `POD_NAME` | The name of the pod in traces. `build` sets it |
| `WEBHOOK_SERVICE` | `build` ran with `--service` |
| `WATCH_NAMESPACE` | `build` ran with `--watch-namespace` |
| `LOG_LEVEL` | You want a level other than `info` |
| `POD_NAME` | You trace with [OpenTelemetry](opentelemetry.md#in-a-cluster) and want each span to name its pod. Use the field reference `metadata.name` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | You send traces to a collector. See [OpenTelemetry](opentelemetry.md#turning-it-on) |

Your own variables, read in `services.New`, go in the same `env`. See [Configuration](configuration.md#variables-the-framework-reads).

<a name="the-manifests-build-writes"></a>
## The manifests build writes

`build` writes the objects that run the operator to `deploy/operator/`:

| File | Holds | When |
|---|---|---|
| `serviceaccount.yaml` | The `ServiceAccount` of the pod, in the operator namespace | Always |
| `bindings.yaml` | One binding for each Role and ClusterRole in `deploy/rbac/role.yaml`: a `ClusterRoleBinding` for a ClusterRole, a `RoleBinding` for a Role | Always |
| `service.yaml` | The `Service` of the webhooks, on port 443 to the `webhook` port | The operator has webhooks or a second version |
| `deployment.yaml` | The `Deployment` that runs the image | Always |

The bindings follow the roles. With `--watch-namespace`, you get a `RoleBinding` for each Role and no `ClusterRoleBinding` for the namespaced rules. The roles `<name>-webhooks`, `<name>-members` and `<name>-leader` get a binding when `build` writes them. The member role in `deploy/rbac/member-role.yaml` has no binding here, because it belongs in each member cluster. See [Multiple clusters](multicluster.md#permissions).

The Deployment has the shape that [the section above](#what-your-deployment-must-match) asks for. It runs one replica, or two when the operator has webhooks or a second version. It names the ports, sets both probes on the health port, sets `POD_NAME` and `POD_NAMESPACE` from the pod, and sets `WEBHOOK_SERVICE` and `WATCH_NAMESPACE` when `build` ran with `--service` and `--watch-namespace`. The container runs as a non-root user with a read-only root filesystem, and `/tmp` is an `emptyDir`.

Set the image with `--image`. It defaults to `<name>:dev`:

```shell
capstan build --out=deploy --image=ghcr.io/acme/tunnel-operator:1.0.0
```

The Deployment for the tunnel operator, with webhooks, looks like this:

```yaml
# deploy/operator/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/name: tunnel-operator
  name: tunnel-operator
  namespace: tunnel-operator
spec:
  replicas: 2
  selector:
    matchLabels:
      app.kubernetes.io/name: tunnel-operator
  template:
    metadata:
      labels:
        app.kubernetes.io/name: tunnel-operator
    spec:
      serviceAccountName: tunnel-operator
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
      containers:
        - name: operator
          image: ghcr.io/acme/tunnel-operator:1.0.0
          env:
            - name: POD_NAME
              valueFrom:
                fieldRef:
                  fieldPath: metadata.name
            - name: POD_NAMESPACE
              valueFrom:
                fieldRef:
                  fieldPath: metadata.namespace
          ports:
            - name: metrics
              containerPort: 8080
            - name: health
              containerPort: 8081
            - name: webhook
              containerPort: 9443
          livenessProbe:
            httpGet:
              path: /healthz
              port: health
          readinessProbe:
            httpGet:
              path: /readyz
              port: health
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
          volumeMounts:
            - name: tmp
              mountPath: /tmp
      volumes:
        - name: tmp
          emptyDir: {}
```

The root filesystem is read-only. The operator writes its webhook certificates to a temporary folder, so `/tmp` is an `emptyDir`. The image runs `/operator run`, so the Deployment sets no `args`.

<a name="patching-the-manifests"></a>
### Patching the manifests

`build` owns `deploy/operator/` and writes it again on each run. To change a field, such as the resources, the node selector or the number of replicas, leave the files as they are and patch them with kustomize. Keep the patch outside `deploy/`:

```yaml
# kustomization.yaml
resources:
  - deploy/operator
patches:
  - target:
      kind: Deployment
      name: tunnel-operator
    patch: |-
      - op: add
        path: /spec/template/spec/containers/0/resources
        value:
          requests:
            cpu: 100m
            memory: 128Mi
```

Then apply it with `kubectl apply -k .`. The ServiceAccount, the bindings and the Service rarely need a patch.

<a name="installing-the-operator"></a>
## Installing the operator

Apply the files in this order. Each step needs the one before it:

```shell
kubectl create namespace tunnel-operator
kubectl apply --server-side -f deploy/crds
kubectl apply --server-side -f deploy/rbac
kubectl apply --server-side -f deploy/operator
kubectl -n tunnel-operator rollout status deployment/tunnel-operator
kubectl apply --server-side -f deploy/webhooks
kubectl apply --server-side -f deploy/settings
```

Wait until each CRD is `Established` before you apply objects of its kind. Apply the webhook configurations after the rollout, so the API server never calls a webhook that has no pod. Apply the settings last, after the operator runs.

The objects in `deploy/operator` name their namespace, so you do not pass `-n` to the `apply`. The namespace must exist first, because `build` does not write it. Apply `deploy/rbac` before `deploy/operator`, so each binding finds its role.

Skip a line when its folder does not exist. An operator with no webhooks has no `deploy/webhooks`.

<a name="upgrading-the-crds"></a>
## Upgrading the CRDs

A tool that installs a chart may apply the files in a `crds/` folder once and never again. Apply new CRDs yourself before you roll out the new image:

```shell
capstan build --out=deploy
kubectl apply --server-side -f deploy/crds
```

The guard in `build` makes this safe. A new image never runs against a CRD that lost a field. See [Upgrading](upgrading.md#rolling-out-the-new-release).

<a name="testing-the-manifests"></a>
## Testing the manifests

Check in your pipeline that the generated files match your code:

```shell
capstan build --out=deploy --check
```

The command writes nothing. It fails and lists the files that differ when `deploy/` is stale, `deploy/operator` included. Pass the same `--image` as for the build. It also runs the breaking-change guard. When you do not keep `deploy/` in Git, the guard is the part of this check that matters.

To learn more about the Go code behind the manifests, check out the [Webhooks](webhooks.md) guide's section on [testing webhooks](webhooks.md#testing-webhooks).
