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

A team must have its namespace in every region where its people work, so engineers in Paris and in Virginia deploy close to home. Each region is its own cluster. The operator runs in one cluster, the hub, and the `Team` objects live there. The namespaces must exist in the others.

A member is a cluster that the hub operator writes to. Declare `Members` on the controller, and return `operator.To` with the objects for each member. Here `Clusters` is a list of member names in the spec of the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator):

```go
// controllers/team/reconcile.go
package team

import (
	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func Reconcile(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	result := operator.Apply()
	for _, cluster := range team.Spec.Clusters {
		result.To(cluster, namespace(team), roleBinding(team), resourceQuota(team), networkPolicy(team))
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
    --namespace team-operator \
    --from-file=kubeconfig=eu-1.kubeconfig
kubectl label secret member-eu-1 --namespace team-operator platform.acme.io/member=eu-1
```

The kubeconfig must hold its credentials inline: a `token`, or `client-certificate-data` and `client-key-data`, with `certificate-authority-data`. The framework refuses a member whose kubeconfig uses `exec`, `auth-provider`, `tokenFile` or a path to a certificate or key file, because whoever can write the Secret could then run a program or read a file in the operator pod. It also refuses `insecure-skip-tls-verify`, unless `Options.AllowInsecureMembers` is true. A refused member fails its reads with `MemberUnreachable`, and the message names the field.

The operator watches these Secrets. A member that you add or remove takes effect without a restart. `r.Members()` returns the names of the members the operator knows now, sorted:

```go
// controllers/team/reconcile.go
for _, cluster := range r.Members() {
	...
}
```

`capstan about` lists the members of the current cluster.

<a name="applying-objects-to-members"></a>
## Applying objects to members

<a name="declaring-the-kinds"></a>
### Declaring the kinds

The controller declares that it uses members, and the kinds it applies to them:

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Members().
	OwnsInMembers[corev1.Namespace]().
	OwnsInMembers[rbacv1.RoleBinding]().
	OwnsInMembers[corev1.ResourceQuota]().
	OwnsInMembers[networkingv1.NetworkPolicy]().
	OwnsInMembers[batchv1.Job]()
```

`To` fails for a kind that is not declared with `OwnsInMembers`. The framework needs the kinds to prune, to watch and to write the [permissions](#permissions).

<a name="choosing-the-members"></a>
### Choosing the members

`operator.To(member, objects...)` server-side applies the objects in that member. Call `To` again on the result for the next member. An object with no name gets the name of the subject. A namespaced object with no namespace gets the namespace of the subject. A `Team` is cluster-scoped, so its objects name their namespace, as the builders of the example do.

A result may carry local objects as well:

```go
// controllers/team/reconcile.go
return operator.Apply(auditRecord(r, team)).To("eu-1", objects(team)...).To("us-1", objects(team)...)
```

Here `objects` returns the namespace, the role binding, the quota, the network policy and the onboarding Job of the team.

<a name="reading-from-members"></a>
## Reading from members

A team needs a pull Secret in each region, and a person or another controller makes it there. The Team names it in `spec.pullSecret`. The reconcile must also know whether the pods of the onboarding Job run. The objects live in the member, so `r.Get` cannot see them. `r.Member` gives a reader for one member, with the reads of the [request](request.md):

```go
// controllers/team/reconcile.go
package team

import (
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func Reconcile(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	eu := r.Member("eu-1")

	secret, err := eu.Require[corev1.Secret](team.Spec.PullSecret, operator.In("platform-system"))
	if err != nil {
		return operator.Fail(err)
	}
	job, err := eu.Owned[batchv1.Job]()
	if err != nil {
		return operator.Fail(err)
	}
	...
}
```

`Get`, `Require`, `Exists`, `List`, `GetKind`, `ListKind` and `Logs` take the same arguments and give the same results as on the request. A namespaced subject reads from its own namespace in the member, unless you pass `operator.In`. A cluster-scoped subject such as a `Team` always passes it. Each read comes from a cache in the operator, so it costs the member nothing.

<a name="declaring-what-you-read"></a>
### Declaring what you read

A read of a kind that the controller did not declare fails. Declare the kinds next to `Members`:

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Members().
	OwnsInMembers[batchv1.Job]().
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
// controllers/team/reconcile.go
pods, err := r.Member("us-1").List[corev1.Pod](map[string]string{"team": team.Name}, operator.In(namespaceName(team.Name)))
```

A subject that read an object with a `Watches` declaration runs again when that object changes in the member. A subject that listed a kind runs again when any object of the kind changes in the namespace it listed.

The framework remembers every value that you read from a Secret in a member, as it does on the hub. In the conditions, the events and the logs, it replaces each value with `[redacted]`.

<a name="reading-what-you-applied"></a>
### Reading what you applied

`Owned` returns the object of a kind that the subject applied into the member, or nil when there is none. The framework finds it by the two labels of [the tracking](#how-the-framework-tracks-the-objects), so you do not rebuild its name. The kind must be declared with `OwnsInMembers`. Unlike `r.Owned`, it returns an error too, because the member may not answer.

```go
// controllers/team/reconcile.go
job, err := r.Member("eu-1").Owned[batchv1.Job]()
```

With several objects of the kind, `Owned` returns the first by namespace and name.

<a name="reading-the-pods-of-a-workload"></a>
### Reading the pods of a workload

`PodsOf` returns the pods that the selector of a Deployment, StatefulSet, DaemonSet, ReplicaSet or Job selects, in the namespace of the workload, sorted by name. It reads the `matchLabels` and the `matchExpressions`. Any other kind, and a workload with no selector, gives an error. Declare `WatchesInMembers[corev1.Pod]()` or `ReadsInMembers[corev1.Pod]()`.

```go
// controllers/team/reconcile.go
job, err := eu.Owned[batchv1.Job]()
if err != nil {
	return operator.Fail(err)
}
if job != nil {
	pods, err := eu.PodsOf(job)
	...
}
```

`r.PodsOf` does the same on the hub, with `Reads[corev1.Pod]()` or `Watches[corev1.Pod]()`.

<a name="reading-kinds-and-logs"></a>
### Reading kinds and logs

`GetKind` and `ListKind` read kinds that have no Go type. `Logs` reads the logs of a pod in the member, with the same options as on the request:

```go
// controllers/team/reconcile.go
out, err := r.Member("eu-1").Logs(pods[0].Name, operator.LogTail(20), operator.In(namespaceName(team.Name)))
```

See [Reading Objects](reading.md#reading-kinds-without-go-types) for the kinds and [the pod logs](reading.md#reading-pod-logs) for the options.

<a name="members-that-fail"></a>
### Members that fail

A member that has no Secret makes each read fail with the reason `MemberUnknown`. A member that does not answer, or whose cache does not sync within ten seconds, makes it fail with `MemberUnreachable`. A cache that does not sync often means the member role lacks the kind: apply the role from `capstan build` again. Return the error with `operator.Fail`, and the subject shows `Ready=False` with a message that names the member. A read stops after ten seconds.

```go
// controllers/team/reconcile.go
if _, err := eu.Require[corev1.Secret](team.Spec.PullSecret, operator.In("platform-system")); err != nil {
	return operator.Fail(err)
}
```

`Exists` returns false and fails the reconcile when the handler returns, as on the request.

The framework asks each connected member for its version every 30 seconds. When a member stops answering, or answers again, it runs the reconcile again for the subjects of the controllers that use members, so they show `MemberUnreachable` or recover with no edit. After a member answers again, the framework waits until the caches of that member match its API server, for up to ten seconds, and runs the reconcile once more, so a read never sees an object that the cache missed during the outage.

<a name="how-the-framework-tracks-the-objects"></a>
## How the framework tracks the objects

A member has no owner reference to the subject, because an owner reference cannot cross clusters. The framework marks each object with two labels: `<group>/subject-uid` holds the UID of the subject, and `<group>/member` holds the name of the member. It also adds annotations for the group, kind, namespace and name of the subject. A label value cannot hold more than 63 characters, so the annotations carry the names.

The framework refuses to apply an object that exists in a member and does not carry the UID of the subject. The reconcile fails with `ErrOwnershipConflict`.

<a name="pruning"></a>
### Pruning

On a controller with `Members`, a result with `Apply` or `To` is the full desired state. It deletes the objects of the subject that it does not list, in every member. Remove a cluster from `spec.clusters`, and the framework deletes the namespace of the team in that cluster.

A subject that drops its last cluster returns `operator.Apply()` or `operator.To("eu-1")` with no objects. Either deletes the objects of the subject in all members. A result with neither, such as `operator.RequeueAfter` or `operator.NotReady` alone, changes nothing in the members.

`Keep` stops the pruning, as it does for `Apply`. A result with an explicit `NotReady` never prunes. A member that the operator cannot reach is never pruned.

<a name="deleting-the-subject"></a>
### Deleting the subject

The framework gives the subject the finalizer `<group>/members` before it applies the first object to a member. A subject that never applied an object has no such finalizer. When the subject is deleted, the framework deletes its objects in every member, and then it removes the finalizer. The framework removes the finalizer too when a result prunes the last member object.

The framework records the members that hold objects of the subject in the annotation `<group>/members`. A member in that list that has no Secret counts like an unreachable one. A Secret that you delete and create again, or relabel, never makes the framework drop a member from the list, and never removes the finalizer.

If a recorded member is unreachable or unknown while the subject is deleted, the subject stays and shows `Ready=False` with the reason `MemberUnreachable` or `MemberUnknown`. The deletion goes on when the member is back. For a member that is gone for good, remove its name from the annotation.

<a name="watching-the-members"></a>
### Watching the members

A change to an applied object in a member runs the reconcile of its subject again. A person who edits the ResourceQuota in `eu-1` by hand sees the framework apply it again. The framework also runs the reconcile again for every subject when a member is added or removed.

<a name="computing-ready"></a>
## Computing Ready

The framework checks the objects in every member with the same rules as local objects, and writes one `Ready` condition. The message names the member of each object that is not ready:

```text
member eu-1: Job onboard: Job in progress. success:0, active: 1, failed: 0
```

A member that has no Secret gives `Ready=False` with the reason `MemberUnknown`. A member that does not answer gives the reason `MemberUnreachable`. A member that refuses an object gives the reason `MemberApplyFailed`, and the reconcile retries with backoff. The message of each names the member. The other members still get their objects.

<a name="permissions"></a>
## Permissions

With `Members`, `capstan build` adds the role `<name>-members` to `rbac/role.yaml`. It gives the hub `get`, `list` and `watch` on Secrets in the namespace of the operator, and nowhere else.

`capstan build` also writes `rbac/member-role.yaml`. It is the ClusterRole that the credentials in a member kubeconfig need. It has one rule for each `OwnsInMembers` kind, `get`, `list` and `watch` for each kind that you [read](#reading-from-members), and `get` on `pods/log` with `ReadsLogsInMembers`. With `--watch-namespace`, it is a Role in that namespace for namespaced kinds, and a ClusterRole for cluster-scoped kinds, as for the hub. Apply it to each member, and bind it to the user or the service account of the kubeconfig. The role follows the kinds only. The credentials also need the `bind` rule of `Options.Permissions` for the `edit` ClusterRole, because the RoleBinding of a team grants it in the member.

<a name="testing-members"></a>
## Testing members

`operatortest.WithMember` starts one more API server for the member and registers it with the operator. `cluster.Member` gives access to it, with the same assertions as the cluster:

```go
// tests/feature/team_test.go
func TestATeamGetsItsNamespaceInEachClusterItNames(t *testing.T) {
	cluster := tests.New(t, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))

	cluster.Create(factory.Team(func(team *v1alpha1.Team) { team.Spec.Clusters = []string{"eu-1", "us-1"} }))

	cluster.Member("eu-1").AssertExists[corev1.Namespace]("team-alpha")
	cluster.Member("us-1").AssertExists[corev1.Namespace]("team-alpha")
}
```

`cluster.Member("eu-1").Pod(pod).Logs(output)` makes `r.Member("eu-1").Logs` return the output for that pod, because the test API server has no kubelet. A pod with no fake returns an error that names it. Create the objects that the reconcile reads with `cluster.Member("eu-1").Create(obj)`.

`cluster.Member("us-1").Stop()` shuts the API server of a member down, to test an unreachable member. The namespace of the test exists in each member.

A reconcile test without a cluster gives the reads of a member with `operatortest.WithMemberObjects("eu-1", objects...)` and `operatortest.WithMemberLogs("eu-1", pod, output)`. `Owned` returns the first object of its kind among those objects, and `PodsOf` reads the pods among them. The test reads the objects that the reconcile applies with `outcome.AppliedTo`:

```go
// controllers/team/reconcile_test.go
func TestATeamAppliesItsNamespaceToEachCluster(t *testing.T) {
	_, outcome := reconcile(t, func(team *v1alpha1.Team) { team.Spec.Clusters = []string{"eu-1", "us-1"} })

	outcome.AppliedTo[corev1.Namespace]("us-1", "team-alpha")
}
```
