# Reading Objects

- [Introduction](#introduction)
- [Reading owned objects](#reading-owned-objects)
- [Reading the pods of a workload](#reading-the-pods-of-a-workload)
- [Getting an object](#getting-an-object)
- [Requiring an object](#requiring-an-object)
- [Checking that an object exists](#checking-that-an-object-exists)
- [Listing objects](#listing-objects)
- [Finding objects by a field](#finding-objects-by-a-field)
- [Reading across namespaces](#reading-across-namespaces)
- [Declaring what you read](#declaring-what-you-read)
- [Reading kinds without Go types](#reading-kinds-without-go-types)
    - [Declaring the kinds](#declaring-the-kinds)
    - [Getting and listing](#getting-and-listing)
    - [Reading any kind](#reading-any-kind)
- [Reading pod logs](#reading-pod-logs)
    - [Declaring the permission](#declaring-the-permission)
    - [Choosing the lines](#choosing-the-lines)
- [Secrets you read](#secrets-you-read)
- [Testing reads](#testing-reads)

<a name="introduction"></a>
## Introduction

A reconcile rarely depends on the spec alone. A `Team` may point at a pull Secret that an admin made. It may need the pods that its onboarding Job started. To decide what to apply, you read the cluster.

You read through the [request](request.md). Every read comes from the cache of the framework, so it is fast and it costs the API server nothing. The request is the only way to read. Writes leave through the result.

```go
// controllers/team/pullsecret.go
package team

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func pullSecret(r *operator.Request, team *v1alpha1.Team) (*corev1.Secret, error) {
	source, err := r.Require[corev1.Secret](team.Spec.PullSecret, operator.In("platform-system"))
	if err != nil {
		return nil, err
	}

	return &corev1.Secret{
		Name:      "pull-secret",
		Namespace: namespaceName(team.Name),
		Type:      source.Type,
		Data:      source.Data,
	}, nil
}
```

The function copies the Secret of the admin into the namespace of the team. It reads the data on each run, so a rotated secret reaches the team. The reads on this page extend the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator).

<a name="reading-owned-objects"></a>
## Reading owned objects

`r.Owned` returns the first object of a kind that the subject owns, or nil when there is none. The kind must be declared with `Owns`.

```go
// controllers/team/onboard.go
if existing := r.Owned[batchv1.Job](); existing != nil {
	return existing.DeepCopy().Spec.Template
}
```

This is the object as it is in the cluster now. Use it for a value that you must not change, such as the pod template of a Job. Kubernetes refuses a change to it.

Take a copy when you reuse a field in a new object, as the example does with `DeepCopy`.

`r.Member("eu-1").Owned` does the same for the objects that the subject applied into a member. See [Multiple clusters](multicluster.md#reading-what-you-applied).

<a name="reading-the-pods-of-a-workload"></a>
## Reading the pods of a workload

A Deployment does not list its pods. `r.PodsOf` returns the pods that the selector of a Deployment, StatefulSet, DaemonSet, ReplicaSet or Job selects, in the namespace of the workload, sorted by name. It handles `matchLabels` and `matchExpressions`.

```go
// controllers/team/pods.go
job := r.Owned[batchv1.Job]()
if job == nil {
	return nil, nil
}

return r.PodsOf(job)
```

Any other kind gives an error, and so does a workload with no selector. The pods are objects that you read, so declare `Reads[corev1.Pod]()` or `Watches[corev1.Pod]()`. The same declaration gives the role the rule it needs. On a member, `r.Member("eu-1").PodsOf(workload)` needs `ReadsInMembers[corev1.Pod]()` or `WatchesInMembers[corev1.Pod]()`. See [Multiple clusters](multicluster.md#reading-the-pods-of-a-workload).

<a name="getting-an-object"></a>
## Getting an object

`r.Get` returns an object of any declared kind by name. It returns nil when the object does not exist, and an error when the read fails.

```go
// controllers/team/pullsecret.go
secret, err := r.Get[corev1.Secret](team.Spec.PullSecret, operator.In("platform-system"))
if err != nil {
	return operator.NotReady("SecretUnreadable", err)
}
if secret == nil {
	return operator.NotReadyf("SecretMissing", "secret %s does not exist", team.Spec.PullSecret)
}
```

Use `r.Get` when a missing object is a normal case that you handle yourself. For an object that must exist, use `r.Require`.

A namespaced subject reads from its own namespace. To read from another one, see [Reading across namespaces](#reading-across-namespaces).

<a name="requiring-an-object"></a>
## Requiring an object

`r.Require` is `r.Get` for an object that must exist. When it is missing, the error writes `Ready=False` with the reason `<Kind>Missing`, such as `SecretMissing`.

```go
// controllers/team/pullsecret.go
secret, err := r.Require[corev1.Secret](team.Spec.PullSecret, operator.In("platform-system"))
if err != nil {
	return operator.Fail(err)
}
```

`operator.Fail` writes the condition that the error carries, so you write no message. The user sees `Secret registry does not exist`. To learn how errors become conditions, read [Error Handling](errors.md).

When you declare the kind with `Watches`, creating the object runs the reconcile again. The user fixes the problem, and the object becomes ready without another edit.

<a name="checking-that-an-object-exists"></a>
## Checking that an object exists

Use `r.Exists` when you need a yes or a no.

```go
// controllers/team/reconcile.go
if !r.Exists[rbacv1.ClusterRole]("edit") {
	return operator.NotReadyf("ClusterRoleMissing", "cluster role edit does not exist")
}
```

A read that fails counts as missing, and it fails the reconcile when the function returns. A failed read never hides as a "no".

<a name="listing-objects"></a>
## Listing objects

`r.List` returns the objects of a kind that carry every label of a selector. A nil selector matches all of them.

```go
// controllers/team/quota.go
quotas, err := r.List[corev1.ResourceQuota](operator.Labels(team))
```

The result is a slice of pointers. `operator.Labels(team)` is the selector that matches what the framework applied for this `Team`.

A namespaced subject lists its own namespace. A cluster-scoped subject, such as a `Team`, lists all namespaces. To list all namespaces from a namespaced subject, pass `operator.InAllNamespaces()`. See [Reading across namespaces](#reading-across-namespaces).

<a name="finding-objects-by-a-field"></a>
## Finding objects by a field

`r.List` selects by label. To find objects by a value inside them, declare an index. An index is a function that returns the values to find an object by. The framework builds it once, in the cache.

This controller finds the teams that name a pull secret:

```go
// controllers/controllers.go
c.Reconcile(pullsecret.Reconcile).Index[v1alpha1.Team]("pullSecret", pullsecret.TeamPullSecret)
```

```go
// controllers/pullsecret/reconcile.go
func TeamPullSecret(team *v1alpha1.Team) []string {
	return []string{team.Spec.PullSecret}
}

func Reconcile(r *operator.Request, secret *corev1.Secret) *operator.Result {
	teams, err := r.ListBy[v1alpha1.Team]("pullSecret", secret.Name)
	if err != nil {
		return operator.Fail(err)
	}
	// ...
}
```

`Index` is also `Reads` for the kind, so use `Watches` as well when a change to the teams must run the reconcile again. `ListBy` follows the rules of `List`: a namespaced subject sees its own namespace, and `operator.In` and `operator.InAllNamespaces` change it.

Two controllers can declare the same index name for the same kind only with the same function. Otherwise the operator stops at startup. `ListBy` on an index that the controller did not declare returns an error with the name of the index and the `Index` call to add.

<a name="reading-across-namespaces"></a>
## Reading across namespaces

By default, a namespaced subject reads in its own namespace. Pass `operator.In` to read in another one.

```go
// controllers/team/pullsecret.go
source, err := r.Require[corev1.Secret](team.Spec.PullSecret, operator.In("platform-system"))
```

`operator.In` works on `Get`, `Require`, `Exists` and `List`. A cluster-scoped kind ignores it. `capstan build` gives the operator a ClusterRole instead of a Role for a kind that you read across namespaces.

To list the objects of every namespace, pass `operator.InAllNamespaces()`. Say a `Site` must refuse a hostname that a `Site` in another namespace already uses:

```go
// controllers/site/hostname.go
sites, err := r.List[v1.Site](nil, operator.InAllNamespaces())
```

`operator.InAllNamespaces()` works on `List`, `ListBy` and `ListKind`, for a namespaced or a cluster-scoped subject. `Get`, `Require`, `Exists`, `GetKind` and `Logs` return an error, because they read one object in one namespace. The last of `In` and `InAllNamespaces` wins.

A change to a listed object in any namespace runs the reconcile again, as for any `List`. When `WATCH_NAMESPACE` limits the operator, the cache holds only those namespaces, so `InAllNamespaces()` lists only them.

<a name="declaring-what-you-read"></a>
## Declaring what you read

Each kind you read must be declared on the controller with `Owns`, `Reads`, `Patches` or `Watches`. A read of another kind returns an error that tells you what to add.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	Watches[corev1.Secret]().
	Reads[rbacv1.ClusterRole]()
```

Use `Watches` when a change must run the reconcile again, and `Reads` when it must not. [Controllers](controllers.md#declaring-the-kinds-a-controller-uses) explains the four calls.

<a name="reading-kinds-without-go-types"></a>
## Reading kinds without Go types

A `Team` may use a `Certificate` that cert-manager made for its namespace. Your operator does not import the types of cert-manager, and it should not. `r.GetKind` and `r.ListKind` read such a kind as an `unstructured.Unstructured`.

```go
// controllers/team/tls.go
package team

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

var certificate = schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "Certificate"}

func certificateReady(r *operator.Request, team *v1alpha1.Team) (bool, error) {
	cert, err := r.GetKind(certificate, team.Name+"-tls", operator.In(namespaceName(team.Name)))
	if err != nil || cert == nil {
		return false, err
	}
	conditions, _, _ := unstructured.NestedSlice(cert.Object, "status", "conditions")

	return len(conditions) > 0, nil
}
```

The platform issuer makes the Certificate `<team>-tls` in the team namespace, and the operator does not apply it. `r.GetKind` returns nil when the object does not exist, as `r.Get` does. A namespaced subject reads from its own namespace, and `operator.In` changes that. A `Team` has no namespace, so it passes `operator.In`.

<a name="declaring-the-kinds"></a>
### Declaring the kinds

A kind without a Go type has no type to declare, so you declare its `schema.GroupVersionKind`:

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	ReadsKind(certificate)
```

`ReadsKind` reads the kind from the cache, like `Reads`. A change does not run the reconcile again. `WatchesKind` is `ReadsKind` with the behavior of `Watches`: a change to an object that a subject read runs that subject again.

`capstan build` gives the operator `get`, `list` and `watch` on the resource of each declared kind. A kind that the operator does not register is treated as namespaced when `build` writes the role. The cluster uses the real scope when the operator runs.

Reading a kind that no controller or webhook declares returns an error that says what to add. A `Validate` or `Mutate` handler declares kinds with `ReadsKind` and `ReadsAllKinds` on the webhook. See [Webhooks](webhooks.md#reading-the-cluster). A kind that no resource serves returns an error that names the kind.

<a name="getting-and-listing"></a>
### Getting and listing

`r.ListKind` takes the same label selector as `r.List`:

```go
// controllers/team/tls.go
certs, err := r.ListKind(certificate, operator.Labels(team))
```

It returns a slice of `unstructured.Unstructured`. A nil selector matches every object.

<a name="reading-any-kind"></a>
### Reading any kind

Some operators cannot name the kinds in advance. A finalizer may list every object that is left in the namespace of a `Team`, whatever its kind. Declare `ReadsAllKinds` on the controller:

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).ReadsAllKinds()
```

With `ReadsAllKinds`, `r.GetKind` and `r.ListKind` read any kind the cluster serves. The reads go to the API server and skip the cache, so each one costs a request. A change never runs the reconcile again.

> [!WARNING]
> `capstan build` gives the operator `get`, `list` and `watch` on every resource in every group, cluster-wide, and prints a warning. This includes Secrets. Prefer `ReadsKind` when you know the kinds.

<a name="reading-pod-logs"></a>
## Reading pod logs

A pod that crashes tells why in its logs, and no object holds that text. Say the team namespace is seeded by an onboarding Job. `r.Logs` returns the logs of a pod as a string, so a condition can carry the reason.

```go
// controllers/team/onboard.go
package team

import (
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func onboardingFailure(r *operator.Request, team *v1alpha1.Team) (string, error) {
	job := r.Owned[batchv1.Job]()
	if job == nil {
		return "", nil
	}
	pods, err := r.PodsOf(job)
	if err != nil || len(pods) == 0 {
		return "", err
	}
	out, err := r.Logs(pods[0].Name, operator.LogTail(5), operator.LogSince(time.Hour), operator.In(namespaceName(team.Name)))
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}
```

The pod is in the namespace of the subject unless you pass `operator.In`. A cluster-scoped subject must pass it.

<a name="declaring-the-permission"></a>
### Declaring the permission

Add `ReadsLogs` to the controller:

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[batchv1.Job]().
	Reads[corev1.Pod]().
	ReadsLogs()
```

`capstan build` then adds `get` on `pods/log` to the role. Without `ReadsLogs`, `r.Logs` returns an error that says so. A `Validate` or `Mutate` handler declares `ReadsLogs` on the webhook, and `r.Logs` then reads at most 1 MiB and stops with the admission timeout. See [Webhooks](webhooks.md#reading-the-cluster).

<a name="choosing-the-lines"></a>
### Choosing the lines

`r.Logs` takes options after the pod name:

| Option | Reads |
|---|---|
| `operator.LogContainer(name)` | The named container. Required when the pod has more than one |
| `operator.LogTail(n)` | The last `n` lines |
| `operator.LogSince(d)` | The lines of the last `d`, rounded up to whole seconds |
| `operator.LogPrevious()` | The previous run of the container, for a container that restarted |
| `operator.LogLimitBytes(n)` | At most `n` bytes. The default is 1 MiB |

`r.Logs` reads at most 1 MiB. Give a tail when a pod may write a lot, or `LogLimitBytes` to change the cap.

<a name="secrets-you-read"></a>
## Secrets you read

The framework remembers every value that you read from a Secret. In the conditions, the events and the logs of the run, it replaces each such value with `[redacted]`. Values shorter than four characters are left alone.

This costs you nothing. You may put an error from an outside system in a condition, and the password stays out of it. To learn more, read [Keeping secrets out of messages](errors.md#keeping-secrets-out-of-messages).

<a name="testing-reads"></a>
## Testing reads

A unit test gives the function the objects it reads. `WithOwned` sets the objects that the subject owns, and `WithObjects` sets the objects that `Get`, `List` and `Exists` see.

```go
// controllers/team/reconcile_test.go
func TestATeamCopiesThePullSecretIntoItsNamespace(t *testing.T) {
	source := &corev1.Secret{
		Name:      "registry",
		Namespace: "platform-system",
		Data:      map[string][]byte{".dockerconfigjson": []byte("kept-config")},
	}

	outcome := operatortest.Reconcile(t, team.Reconcile, factory.Team(func(team *v1alpha1.Team) { team.Spec.PullSecret = "registry" }),
		operatortest.WithObjects(source))

	got := outcome.Applied[corev1.Secret]("pull-secret")
	if string(got.Data[".dockerconfigjson"]) != "kept-config" {
		t.Errorf("got.Data[%q] = %q, want %q", ".dockerconfigjson", got.Data[".dockerconfigjson"], "kept-config")
	}
}
```

`ListBy` needs the index function in a unit test too. Give it with `operatortest.WithIndex("pullSecret", pullsecret.TeamPullSecret)`.

`WithObjects` also feeds `r.GetKind` and `r.ListKind`: give it `*unstructured.Unstructured` objects. `operatortest.WithLogs(pod, output)` makes `r.Logs` return the output for that pod. A pod with no fake returns an error that names it.

In a cluster test, `cluster.Pod(pod).Logs(output)` does the same, because the test API server has no kubelet to serve logs.

`PodsOf` reads the pods that you give to `WithObjects`.

`WithOwned` makes the subject the owner of each object, as the framework does in a cluster. A unit test never refuses a read of a kind. Check the declarations in a feature test, against a real API server.

To learn more, check out the guide's section on [The Request](request.md).
