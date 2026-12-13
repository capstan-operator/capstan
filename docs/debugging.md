# Debugging

- [Introduction](#introduction)
- [Explaining an object](#explaining-an-object)
- [Choosing the object](#choosing-the-object)
- [Where the answer comes from](#where-the-answer-comes-from)
    - [In a local run](#in-a-local-run)
    - [In a cluster](#in-a-cluster)
- [Reading the answer](#reading-the-answer)
- [What the operator records](#what-the-operator-records)
- [Testing a trace](#testing-a-trace)

<a name="introduction"></a>
## Introduction

An object stays `Ready=False`. The condition says `Progressing`, and nothing else. You read the logs, then the events, then you read the code to find which object the handler waited for.

The operator already knows the answer. During each reconcile it records what it read, what it applied, what it pruned and how it computed `Ready`. The `explain` command prints that record for one object.

```shell
operator explain website/docs
```

<a name="explaining-an-object"></a>
## Explaining an object

`explain` takes a kind and a name. The kind may be the kind (`Website`), its plural (`websites`), a short name from `ShortNames()` (`ws`) or the plural with its group (`websites.sites.acme.io`). Case does not matter. Only the kinds that a controller reconciles are known.

```shell
operator explain website/docs
operator explain ws docs -n staging
```

`-n` or `--namespace` sets the namespace. Without it, the command uses the namespace of the current context in your kubeconfig, or `default`. A cluster-scoped kind has no namespace.

`-o json` prints the raw trace, with the source in a `source` field. Use it in a script or give it to an agent.

<a name="choosing-the-object"></a>
## Choosing the object

Leave out the name, or the kind, and the command asks for it. Both menus search as you type. Each object shows its `Ready` status and reason, so you see which ones are stuck.

```shell
operator explain website
operator explain
```

Without a terminal, a missing argument is an error that prints the usage line. The command never waits for an answer that cannot come.

<a name="where-the-answer-comes-from"></a>
## Where the answer comes from

The first line of the output names the source. The operator keeps the traces in memory and serves them on its debug port, at `/debug/explain`. The port listens on `127.0.0.1` only, so the pod network cannot read it, and a port forward can. The endpoint is read-only and carries no Secret data.

Run `explain` from the folder of the operator project. It is a command of your operator, so it knows your kinds, their plurals and their short names. To debug an operator in a cluster, check out the project at the version that runs there, then point `explain` at that cluster with `--kubeconfig` or `--context`. You need the rights to read the leader lease and the pods of the operator, and to forward ports to its pods (`pods/portforward`).

<a name="in-a-local-run"></a>
### In a local run

`operator dev` picks a free debug port, passes it to the operator and writes it to `bin/dev/health`. `explain` reads that file and asks `localhost`. Pass `--debug-port` to `operator dev` to choose the port, or `--debug-port=0` to turn the endpoint off. Then `explain` has no local operator to ask.

<a name="in-a-cluster"></a>
### In a cluster

Without `bin/dev/health`, `explain` uses the cluster of your kubeconfig. It reads the leader lease of the operator, finds the pod that holds it, and opens a port forward to the debug port of that pod (8082, or `--debug-port`). You need the right to forward ports to the pod. Without the right to read the lease, the command falls back to the label below.

Only the leader has the traces of its reconciles. A pod that is not the leader answers with the name of the leader, and `explain` forwards to that pod.

| Flag | Use |
|---|---|
| `--pod` | Ask this pod and skip the lease |
| `--debug-port` | The debug port of the operator, 8082 by default |
| `--operator-namespace` | The namespace of the operator, `POD_NAMESPACE` or the operator name by default |
| `--kubeconfig`, `--context` | The cluster to use |

Without a lease, the command picks the first ready pod with the label `app.kubernetes.io/name` set to the operator name.

<a name="reading-the-answer"></a>
## Reading the answer

```text
source: pod sites/sites-6f7c9 of the cluster, through a port forward
Website default/docs                          Ready=False  Progressing  (4m ago)
  generation 7, observed 7, last reconcile 12s ago, took 84ms, next in 30s (RequeueAfter)
Read
  Secret     default/docs-tls   found    (Watches)
  ConfigMap  default/site-theme missing  (Require, Watches: creating it runs this again)
Applied
  Deployment  default/docs  InProgress  1/3 replicas available
Pruned
  Service  default/docs-old  deleted  (the handler did not list it)
Ready
  Progressing: Deployment docs: InProgress, computed by kstatus
Errors
  none in the last 5 reconciles
```

- The header gives the `Ready` condition and how long ago it changed.
- The second line compares the generation with the one the operator observed. A gap means the operator has not seen the last change of the spec.
- `Read` lists each `Get`, `List`, `Require`, `Exists` and `PodsOf` call, with the declaration that allowed it. A read that is only declared with `Reads` does not run the reconcile again when the object appears. The line says so.
- `Applied` and `Pruned` list the objects of the hub and of each member, with the status that kstatus computed.
- `Ready` says if the operator computed the condition or if the handler set it with `Ready` or `NotReady`. When the handler overrides it, the line also gives what kstatus said.
- `Errors` lists the errors of the last five reconciles. The JSON gives the retry count and the cause of the next reconcile: `RequeueAfter`, `Every`, `Backoff` or `Error`.

<a name="what-the-operator-records"></a>
## What the operator records

The operator keeps the last five traces of each object, for at most 2000 objects. It drops the objects it has not reconciled for the longest time first, and an object that is deleted. A restart empties the traces, and the next reconcile fills them again.

Recording adds no call to the API server. The trace holds names and statuses. It never holds the data of a Secret, and every message goes through the same redaction as the conditions.

> [!NOTE]
> The trace lives in the memory of the leader. After a change of leader, the new leader has no trace of the old reconciles until it reconciles the object once. Wake all objects with `operator.Wake` to fill them at once.

<a name="testing-a-trace"></a>
## Testing a trace

`cluster.Operator().Explain[T](name)` returns the traces of an object, newest first, once the operator has reconciled it. It reads them through the same handler that serves the endpoint.

```go
// tests/feature/website_test.go
func TestAMissingThemeIsInTheTrace(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(website("docs"))

	trace := cluster.Operator().AssertTrace[v1.Website]("docs", "the theme read", func(tr operator.Trace) bool {
		return len(tr.Reads) > 0
	})
	if trace.Reads[0].Found {
		t.Errorf("trace.Reads[0].Found = true, want false")
	}
}
```

`AssertTrace` polls until one of the kept traces satisfies the check, and returns the newest one that does.
