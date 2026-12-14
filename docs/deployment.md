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
- [The manifests you write](#the-manifests-you-write)
- [Installing the operator](#installing-the-operator)
- [Upgrading the CRDs](#upgrading-the-crds)
- [Testing the manifests](#testing-the-manifests)

<a name="introduction"></a>
## Introduction

To run your operator in a cluster you need four things: the CRDs, the RBAC rules, an image, and a Deployment that runs it. The framework writes the first two from your Go code. The starter gives you the image recipe. You write the Deployment.

The framework ships no Deployment and no chart. Your cluster, your registry and your policies differ too much for one file. The examples in `examples/` each hold a `manifests/operator.yaml` that you may copy.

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
| `deploy/rbac/member-role.yaml` | The ClusterRole to apply in each member cluster, when a controller declares `Members` |
| `deploy/webhooks/` | The validating and mutating webhook configurations, when you have webhooks |
| `deploy/settings/` | One object for each settings kind, so an admin has something to edit |
| `api/<version>/schema.json` | The schema of each version, which the next build compares against |

The command first compares each schema with `schema.json`. It fails and writes nothing when a field is removed, renamed or changes type in a released version. See [API Versions](versions.md).

An operator with webhooks or a second version also gets a Role named `<name>-webhooks` in its namespace. It lets the operator write its own certificate Secret. You do not create certificates. The operator makes a CA, serves the webhooks with it and puts it in the configurations.

> [!WARNING]
> Never edit a file in `deploy/` by hand. The next `capstan build` deletes the folders it owns and writes them again.

<a name="choosing-the-namespace-and-the-service"></a>
### Choosing the namespace and the Service

Both default to `Options.Name`. The CRDs and the webhook configurations call the Service in that namespace. Change them with flags:

```shell
capstan build --out=deploy --service=tunnel-webhooks --namespace=tunnel-system
```

Then tell the running operator. Set `WEBHOOK_SERVICE` to the Service name. Set `POD_NAMESPACE` to the namespace of the pod. See [Environment variables](#environment-variables).

<a name="watching-one-namespace"></a>
### Watching one namespace

By default the operator watches every namespace and gets a ClusterRole. For one namespace, pass `--watch-namespace`:

```shell
capstan build --out=deploy --watch-namespace=db
```

The command writes a Role in `db` instead of a ClusterRole, and a Role for leader election in the operator namespace. Set `WATCH_NAMESPACE=db` in the Deployment. The flag fails when a controller reconciles a cluster-scoped kind.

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

`capstan about` prints what the binary expects. The Deployment must agree with it:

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

The webhook configurations call the Service on port 443. Send it to the `webhook` port of the container, and select the pods with their label:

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

The framework does not check the count. The Deployment sets it. In a cluster, leader election is on, so one replica reconciles, and the others wait to take over.

<a name="environment-variables"></a>
### Environment variables

| Variable | Set it when |
|---|---|
| `POD_NAMESPACE` | The operator has webhooks or declares `Members`. Use the field reference `metadata.namespace`. Without it, the operator reads the namespace of its service account |
| `WEBHOOK_SERVICE` | `build` ran with `--service` |
| `WATCH_NAMESPACE` | `build` ran with `--watch-namespace` |
| `LOG_LEVEL` | You want a level other than `info` |
| `POD_NAME` | You trace with [OpenTelemetry](opentelemetry.md#in-a-cluster) and want each span to name its pod. Use the field reference `metadata.name` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | You send traces to a collector. See [OpenTelemetry](opentelemetry.md#turning-it-on) |

Your own variables, read in `services.New`, go in the same `env`. See [Configuration](configuration.md#variables-the-framework-reads).

<a name="the-manifests-you-write"></a>
## The manifests you write

`build` does not write the objects that run the operator. You write four:

| Object | Why |
|---|---|
| `ServiceAccount` | The identity of the pod |
| `ClusterRoleBinding` | Binds the ClusterRole from `deploy/rbac/role.yaml` to the account |
| `RoleBinding` | Binds the `<name>-webhooks` Role, when the operator has webhooks |
| `Deployment` | Runs the image |

With `--watch-namespace`, bind each Role that `build` wrote and not the ClusterRole.

With `Members`, bind the `<name>-members` Role in the operator namespace. Apply `deploy/rbac/member-role.yaml` and bind it in each member cluster, then register each member with a Secret. See [Multiple clusters](multicluster.md#permissions).

A Deployment for the tunnel operator looks like this:

```yaml
# manifests/operator.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: tunnel-operator
  labels:
    app.kubernetes.io/name: tunnel-operator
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

The root filesystem is read-only. The operator writes its webhook certificates to a temporary folder, so `/tmp` is an `emptyDir`.

<a name="installing-the-operator"></a>
## Installing the operator

Apply the files in this order. Each step needs the one before it:

```shell
kubectl create namespace tunnel-operator
kubectl apply --server-side -f deploy/crds
kubectl apply --server-side -f deploy/rbac
kubectl apply --server-side -n tunnel-operator -f manifests
kubectl -n tunnel-operator rollout status deployment/tunnel-operator
kubectl apply --server-side -f deploy/webhooks
kubectl apply --server-side -f deploy/settings
```

Wait until each CRD is `Established` before you apply objects of its kind. Apply the webhook configurations after the rollout, so the API server never calls a webhook that has no pod. Apply the settings last, after the operator runs.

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

The command writes nothing. It fails and lists the files that differ when `deploy/` is stale. It also runs the breaking-change guard. When you do not keep `deploy/` in Git, the guard is the part of this check that matters.

To learn more about the Go code behind the manifests, check out the [Webhooks](webhooks.md) guide's section on [testing webhooks](webhooks.md#testing-webhooks).
