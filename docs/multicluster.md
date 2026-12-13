# Multiple clusters

- [Introduction](#introduction)
- [Registering a member](#registering-a-member)
- [Applying objects to members](#applying-objects-to-members)
    - [Declaring the kinds](#declaring-the-kinds)
    - [Choosing the members](#choosing-the-members)
- [Reading from members](#reading-from-members)
    - [Declaring what you read](#declaring-what-you-read)
    - [Getting and listing](#getting-and-listing)
    - [Reading what you applied](#reading-what-you-applied)
    - [Reading the pods of a workload](#reading-the-pods-of-a-workload)
    - [Reading kinds and logs](#reading-kinds-and-logs)
    - [Members that fail](#members-that-fail)
- [How the framework tracks the objects](#how-the-framework-tracks-the-objects)
    - [Pruning](#pruning)
    - [Deleting the subject](#deleting-the-subject)
    - [Watching the members](#watching-the-members)
- [Computing Ready](#computing-ready)
- [Permissions](#permissions)
- [Testing members](#testing-members)

<a name="introduction"></a>
## Introduction

A Website must run in every region of a company, so users near Paris and users near Virginia get a fast answer. Each region is its own cluster. The operator runs in one cluster, the hub, and the `Website` objects live there. The Deployments must run in the others.

A member is a cluster that the hub operator writes to. Declare `Members` on the controller, and return `operator.To` with the objects for each member:

```go
// controllers/website/reconcile.go
package website

import (
	"github.com/capstan-operator/capstan"

	"acme/api/v1"
)

func Reconcile(r *operator.Request, site *v1.Website) *operator.Result {
	result := operator.Apply()
	for _, region := range site.Spec.Regions {
		result.To(region, deployment(site))
	}

	return result
}
```

An operator that does not call `Members` is the same as before. It reads no Secrets, adds no finalizer and opens no connection to another cluster.

<a name="registering-a-member"></a>
## Registering a member

A member is a Secret in the namespace of the operator. The Secret has a label named `<group>/member`, where `<group>` is `Options.Group`, or `Options.Name` when the group is empty. The label value is the name of the member. An empty value uses the name of the Secret. The `kubeconfig` key holds a kubeconfig for the member:

```shell
kubectl create secret generic member-eu-1 \
    --namespace websites \
    --from-file=kubeconfig=eu-1.kubeconfig
kubectl label secret member-eu-1 --namespace websites cdn.acme.io/member=eu-1
```

The operator watches these Secrets. A member that you add or remove takes effect without a restart. `r.Members()` returns the names of the members the operator knows now, sorted:

```go
// controllers/website/reconcile.go
for _, region := range r.Members() {
	...
}
```

`operator about` lists the members of the current cluster.

<a name="applying-objects-to-members"></a>
## Applying objects to members

<a name="declaring-the-kinds"></a>
### Declaring the kinds

The controller declares that it uses members, and the kinds it applies to them:

```go
// controllers/controllers.go
c.Reconcile(website.Reconcile).
	Members().
	OwnsInMembers[appsv1.Deployment]().
	OwnsInMembers[corev1.Service]()
```

`To` fails for a kind that is not declared with `OwnsInMembers`. The framework needs the kinds to prune, to watch and to write the [permissions](#permissions).

<a name="choosing-the-members"></a>
### Choosing the members

`operator.To(member, objects...)` server-side applies the objects in that member. Call `To` again on the result for the next member. An object with no name gets the name of the subject. A namespaced object with no namespace gets the namespace of the subject, so the namespace must exist in the member.

A result may carry local objects as well:

```go
// controllers/website/reconcile.go
return operator.Apply(config(site)).To("eu-1", deployment(site)).To("us-1", deployment(site))
```

<a name="reading-from-members"></a>
## Reading from members

A Website needs a TLS Secret in each region, and a person or another controller makes it there. The Website names it in `spec.tlsSecretName`. The reconcile must also know whether the pods of the Website run. The objects live in the member, so `r.Get` cannot see them. `r.Member` gives a reader for one member, with the reads of the [request](request.md):

```go
// controllers/website/reconcile.go
package website

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"acme/api/v1"
)

func Reconcile(r *operator.Request, site *v1.Website) *operator.Result {
	eu := r.Member("eu-1")

	cert, err := eu.Require[corev1.Secret](site.Spec.TLSSecretName)
	if err != nil {
		return operator.Fail(err)
	}
	deployment, err := eu.Owned[appsv1.Deployment]()
	if err != nil {
		return operator.Fail(err)
	}
	...
}
```

`Get`, `Require`, `Exists`, `List`, `GetKind`, `ListKind` and `Logs` take the same arguments and give the same results as on the request. A namespaced subject reads from its own namespace in the member, unless you pass `operator.In`. Each read comes from a cache in the operator, so it costs the member nothing.

<a name="declaring-what-you-read"></a>
### Declaring what you read

A read of a kind that the controller did not declare fails. Declare the kinds next to `Members`:

```go
// controllers/controllers.go
c.Reconcile(website.Reconcile).
	Members().
	OwnsInMembers[appsv1.Deployment]().
	ReadsInMembers[corev1.Secret]().
	WatchesInMembers[corev1.Pod]().
	ReadsLogsInMembers()
```

| Declaration | Lets you read | A change in the member |
|---|---|---|
| `ReadsInMembers[U]()` | Every object of `U` in the member | Does nothing |
| `WatchesInMembers[U]()` | Every object of `U` in the member | Runs again the subjects that read it last time |
| `ReadsKindInMembers(gvks...)` | `GetKind` and `ListKind` of those kinds | Does nothing |
| `WatchesKindInMembers(gvks...)` | `GetKind` and `ListKind` of those kinds | Runs again the subjects that read it last time |
| `ReadsLogsInMembers()` | `Logs` | Does nothing |

They match `Reads`, `Watches`, `ReadsKind`, `WatchesKind` and `ReadsLogs` on the hub. Each member keeps a cache of every kind that you read, whoever made the objects. A kind that you only declare with `OwnsInMembers` caches the labelled objects only. You read it with `Owned`, and with `Get` or `List` once you declare it with `ReadsInMembers` or `WatchesInMembers` too. A read without `Members` fails when the operator starts.

Member reads follow the namespaces of the hub. With `WATCH_NAMESPACE`, each member cache holds only those namespaces. A read of another namespace fails. Without it, a member cache holds the whole member.

A read of a kind that you did not declare returns an error that names the member:

```text
member eu-1: *v1.Secret is not declared on the controller, add ReadsInMembers or WatchesInMembers
```

<a name="getting-and-listing"></a>
### Getting and listing

`Get` returns nil for an object that is not there. `Require` writes `Ready=False` with the reason `<Kind>Missing`, and its message names the member. `List` takes a label selector, as on the request:

```go
// controllers/website/reconcile.go
pods, err := r.Member("us-1").List[corev1.Pod](map[string]string{"app": site.Name})
```

A subject that read an object with a `Watches` declaration runs again when that object changes in the member. A subject that listed a kind runs again when any object of the kind changes in the namespace it listed.

The framework remembers every value that you read from a Secret in a member, as it does on the hub. In the conditions, the events and the logs, it replaces each value with `[redacted]`.

<a name="reading-what-you-applied"></a>
### Reading what you applied

`Owned` returns the object of a kind that the subject applied into the member, or nil when there is none. The framework finds it by the two labels of [the tracking](#how-the-framework-tracks-the-objects), so you do not rebuild its name. The kind must be declared with `OwnsInMembers`. Unlike `r.Owned`, it returns an error too, because the member may not answer.

```go
// controllers/website/reconcile.go
deployment, err := r.Member("eu-1").Owned[appsv1.Deployment]()
```

With several objects of the kind, `Owned` returns the first by namespace and name.

<a name="reading-the-pods-of-a-workload"></a>
### Reading the pods of a workload

`PodsOf` returns the pods that the selector of a Deployment, StatefulSet, DaemonSet, ReplicaSet or Job selects, in the namespace of the workload, sorted by name. It reads the `matchLabels` and the `matchExpressions`. Any other kind, and a workload with no selector, gives an error. Declare `WatchesInMembers[corev1.Pod]()` or `ReadsInMembers[corev1.Pod]()`.

```go
// controllers/website/reconcile.go
deployment, err := eu.Owned[appsv1.Deployment]()
if err != nil {
	return operator.Fail(err)
}
if deployment != nil {
	pods, err := eu.PodsOf(deployment)
	...
}
```

`r.PodsOf` does the same on the hub, with `Reads[corev1.Pod]()` or `Watches[corev1.Pod]()`.

<a name="reading-kinds-and-logs"></a>
### Reading kinds and logs

`GetKind` and `ListKind` read kinds that have no Go type. `Logs` reads the logs of a pod in the member, with the same options as on the request:

```go
// controllers/website/reconcile.go
out, err := r.Member("eu-1").Logs(pods[0].Name, operator.LogTail(20))
```

See [Reading Objects](reading.md#reading-kinds-without-go-types) for the kinds and [the pod logs](reading.md#reading-pod-logs) for the options.

<a name="members-that-fail"></a>
### Members that fail

A member that has no Secret makes each read fail with the reason `MemberUnknown`. A member that does not answer, or whose cache does not sync within ten seconds, makes it fail with `MemberUnreachable`. A cache that does not sync often means the member role lacks the kind: apply the role from `operator build` again. Return the error with `operator.Fail`, and the subject shows `Ready=False` with a message that names the member. A read stops after ten seconds.

```go
// controllers/website/reconcile.go
if _, err := eu.Require[corev1.Secret](site.Spec.TLSSecretName); err != nil {
	return operator.Fail(err)
}
```

`Exists` returns false and fails the reconcile when the handler returns, as on the request.

<a name="how-the-framework-tracks-the-objects"></a>
## How the framework tracks the objects

A member has no owner reference to the subject, because an owner reference cannot cross clusters. The framework marks each object with two labels: `<group>/subject-uid` holds the UID of the subject, and `<group>/member` holds the name of the member. It also adds annotations for the group, kind, namespace and name of the subject. A label value cannot hold more than 63 characters, so the annotations carry the names.

The framework refuses to apply an object that exists in a member and does not carry the UID of the subject. The reconcile fails with `ErrOwnershipConflict`.

<a name="pruning"></a>
### Pruning

On a controller with `Members`, a result with `Apply` or `To` is the full desired state. It deletes the objects of the subject that it does not list, in every member. Remove a region from the spec, and the framework deletes the Deployment in that region.

A subject that drops its last region returns `operator.Apply()` or `operator.To("eu-1")` with no objects. Either deletes the objects of the subject in all members. A result with neither, such as `operator.RequeueAfter` or `operator.NotReady` alone, changes nothing in the members.

`Keep` stops the pruning, as it does for `Apply`. A result with an explicit `NotReady` never prunes. A member that the operator cannot reach is never pruned.

<a name="deleting-the-subject"></a>
### Deleting the subject

The framework gives the subject the finalizer `<group>/members` before it applies the first object to a member. A subject that never applied an object has no such finalizer. When the subject is deleted, the framework deletes its objects in every member, and then it removes the finalizer. The framework removes the finalizer too when a result prunes the last member object.

The framework records the members that hold objects of the subject in the annotation `<group>/members`. A member in that list that has no Secret counts like an unreachable one. A Secret that you delete and create again, or relabel, never makes the framework drop a member from the list, and never removes the finalizer.

If a recorded member is unreachable or unknown while the subject is deleted, the subject stays and shows `Ready=False` with the reason `MemberUnreachable` or `MemberUnknown`. The deletion goes on when the member is back. For a member that is gone for good, remove its name from the annotation.

<a name="watching-the-members"></a>
### Watching the members

A change to an applied object in a member runs the reconcile of its subject again. A person who edits the Deployment in `eu-1` by hand sees the framework apply it again. The framework also runs the reconcile again for every subject when a member is added or removed.

<a name="computing-ready"></a>
## Computing Ready

The framework checks the objects in every member with the same rules as local objects, and writes one `Ready` condition. The message names the member of each object that is not ready:

```text
member eu-1: Deployment web: Replicas: 0/1
```

A member that has no Secret gives `Ready=False` with the reason `MemberUnknown`. A member that does not answer gives the reason `MemberUnreachable`. A member that refuses an object gives the reason `MemberApplyFailed`, and the reconcile retries with backoff. The message of each names the member. The other members still get their objects.

<a name="permissions"></a>
## Permissions

With `Members`, `operator build` adds the role `<name>-members` to `rbac/role.yaml`. It gives the hub `get`, `list` and `watch` on Secrets in the namespace of the operator, and nowhere else.

`operator build` also writes `rbac/member-role.yaml`. It is the ClusterRole that the credentials in a member kubeconfig need. It has one rule for each `OwnsInMembers` kind, `get`, `list` and `watch` for each kind that you [read](#reading-from-members), and `get` on `pods/log` with `ReadsLogsInMembers`. With `--watch-namespace`, it is a Role in that namespace for namespaced kinds, and a ClusterRole for cluster-scoped kinds, as for the hub. Apply it to each member, and bind it to the user or the service account of the kubeconfig.

<a name="testing-members"></a>
## Testing members

`operatortest.WithMember` starts one more API server for the member and registers it with the operator. `cluster.Member` gives access to it, with the same assertions as the cluster:

```go
// tests/feature/website_test.go
func TestAWebsiteRunsInEachRegionItNames(t *testing.T) {
	cluster := tests.New(t, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))

	cluster.Create(factory.Website(func(w *v1.Website) { w.Spec.Regions = []string{"eu-1", "us-1"} }))

	cluster.Member("eu-1").AssertExists[appsv1.Deployment]("web")
	cluster.Member("us-1").AssertExists[appsv1.Deployment]("web")
}
```

`cluster.Member("eu-1").Pod(pod).Logs(output)` makes `r.Member("eu-1").Logs` return the output for that pod, because the test API server has no kubelet. A pod with no fake returns an error that names it. Create the objects that the reconcile reads with `cluster.Member("eu-1").Client()`.

`cluster.Member("us-1").Stop()` shuts the API server of a member down, to test an unreachable member. The namespace of the test exists in each member.

A reconcile test without a cluster gives the reads of a member with `operatortest.WithMemberObjects("eu-1", objects...)` and `operatortest.WithMemberLogs("eu-1", pod, output)`. `Owned` returns the first object of its kind among those objects, and `PodsOf` reads the pods among them. The test reads the objects that the reconcile applies with `outcome.AppliedTo`:

```go
// controllers/website/reconcile_test.go
func TestAWebsiteAppliesItsDeploymentToEachRegion(t *testing.T) {
	outcome := reconcile(t, factory.Website(func(w *v1.Website) { w.Spec.Regions = []string{"eu-1", "us-1"} }))

	outcome.AppliedTo[appsv1.Deployment]("us-1", "web")
}
```
