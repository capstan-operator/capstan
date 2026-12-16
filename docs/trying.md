# Trying Your Operator

- [Introduction](#introduction)
- [Applying an object](#applying-an-object)
- [Setting fields from the command line](#setting-fields-from-the-command-line)
- [Editing the YAML](#editing-the-yaml)
- [Applying a file](#applying-a-file)
- [Reusing an object](#reusing-an-object)
    - [Applying every saved object](#applying-every-saved-object)
    - [Sharing samples](#sharing-samples)
- [Shell completion](#shell-completion)
- [Available flags](#available-flags)

<a name="introduction"></a>
## Introduction

To try an operator you need objects of its kinds. A hand-written manifest is easy to get wrong. A field has a limit you forgot, or a rule that you must read in Go to know.

`capstan apply` reads the schema that `capstan build` writes for your kinds. It asks for the fields, checks every answer with the limits and CEL rules of the kind, and applies the object with server-side apply. Then it waits for the `Ready` condition:

```shell
capstan apply Greeting jing --set greet="Jing Yang"
```

```text
✔  Applied Greeting default/jing  18ms
│
✔  Ready  257ms
```

The command talks to the cluster of your kubeconfig, the same way as [`capstan explain`](development.md#asking-why-an-object-is-not-ready). With `capstan dev`, pass the same `KUBECONFIG`.

<a name="applying-an-object"></a>
## Applying an object

Run the command with no argument, and it asks which kind you want. Give the kind, or the kind and the name, to skip those questions:

```shell
capstan apply
capstan apply Database
capstan apply Database orders
```

The form follows the schema of the kind:

| Field | The form asks |
|---|---|
| A string | A text. The `Pattern` rule is checked, and a wrong answer is asked again. |
| A number with `Min` or `Max` | A number. The limits show as a hint. |
| A bool | Yes or no. |
| A field with `In(...)` | A choice between the values. |
| A quantity such as `20Gi` | A text, parsed as a Kubernetes quantity. |
| A duration such as `5m` | A text, parsed like a Go duration. `5 minutes` is refused. |
| A struct | A section on the rail, titled with the path, such as `storage › size`. |
| A struct that is optional | "Configure backup?" first. No skips the section. |
| A list of strings | One value for each line. An empty line ends the list. |
| A list of structs | "Add a schema?" and then one section for each item, such as `schemas[0] › name`. |
| A map of strings | One `key=value` for each line. |

The form asks the fields that have no default. Press Enter on a default and the field stays out of the YAML, so the CRD stays the one source of the default. A last question, "Edit optional fields?", lists the fields that have a default. Pass `--all` with a kind to ask them all.

After each section, the form checks the CEL rules of that section. When a rule fails, the form shows its message with `▲` and asks again only the fields that the rule names:

```text
▲  keep must be at least every
│
◆  delivery › every ──────────────────────────────────────────────╮
│  5  (min 1)                                                     │
├─────────────────────────────────────────────────────────────────╯
```

When the object already exists in the cluster, every question starts from the value it has. The cluster wins over a saved file.

Without a terminal, or with `CI` set, the form never asks. Give every required field with `--set`. The command names the ones that are missing:

```text
error: Database default/orders is not valid
   = note: engine is required
   = help: add --set engine=<value>
```

<a name="setting-fields-from-the-command-line"></a>
## Setting fields from the command line

`--set` takes a path from the `spec` and a value. It skips the question for that field:

```shell
capstan apply Database orders \
  --set replicas=3 \
  --set storage.size=20Gi \
  --set schemas[0].name=orders \
  --set labels.team=db
```

A dot goes into a struct or a map. `[0]` picks an item of a list, and the next free index adds an item. A list of strings or numbers takes a comma: `--set tags=a,b`. A value for a struct or a list of structs is YAML: `--set 'storage={"size":"20Gi"}'`.

The command checks the path and the value against the schema before it does anything. It names the closest field when a path is wrong:

```text
error: cannot use --set replica=3
   = unknown field replica, did you mean replicas
```

`--dry-run` prints the YAML and applies nothing. It also works without a cluster:

```shell
capstan apply Database orders --set engine=mysql --set storage.class=fast --dry-run
```

<a name="editing-the-yaml"></a>
## Editing the YAML

`--edit` opens `$VISUAL` or `$EDITOR` with the whole object. Each field has a comment above it with its description, its default and its limits:

```yaml
spec:
  # Replicas is how many pods the database runs.
  # default 1 · min 1, max 9
  # replicas: 1
```

A field that has no value is a comment. Remove the `#` to set it. The command validates the file when you close the editor. When it is not valid, it shows why and offers to open the editor again.

<a name="applying-a-file"></a>
## Applying a file

`-f` validates every object of a file against the schema and the CEL rules, then applies it. A file may hold several objects. A field that the schema no longer has is dropped, and the command says so:

```shell
capstan apply -f orders.yaml
```

<a name="reusing-an-object"></a>
## Reusing an object

After a successful apply, the command writes the object to `bin/apis/<kind>/<name>.yaml`. The namespace is in the file. Git ignores `bin/`, and the file is the last object that you applied.

When the object is not in the cluster, for example after you delete it, and a saved file exists, the command offers it:

```text
◆  Reuse orders from last time? ──────────────────────────────────╮
│  ● Yes / ○ No                                                   │
├─────────────────────────────────────────────────────────────────╯
```

Yes applies the file after it validates it. A field that no longer validates, because you changed a limit in Go, is asked again. The other fields stay as they were. No starts a new form. Without a terminal, the command reuses the file.

<a name="applying-every-saved-object"></a>
### Applying every saved object

`--all` without a kind applies every file of `bin/apis`. It validates each one and prints one line for each object:

```shell
capstan apply --all
```

```text
✔  Greeting default/cel  18ms
│
✔  Greeting default/hello  6ms
```

A file that does not validate fails alone. The command names it at the end and exits with code 1.

<a name="sharing-samples"></a>
### Sharing samples

`--save` writes the same file into a folder that you commit, with the same layout:

```shell
capstan apply Database orders --set engine=mysql --set storage.class=fast --save samples
```

The file lands in `samples/database/orders.yaml`. It is a plain Kubernetes object, so a test can read it, and a teammate can run `capstan apply -f samples/database/orders.yaml`.

<a name="shell-completion"></a>
## Shell completion

`capstan completion zsh`, `bash` or `fish` prints the script. After you load it, the Tab key completes inside a project:

- The first argument lists the kinds with their descriptions.
- The second argument lists the names of the objects in the cluster and the names saved in `bin/apis`.
- `--set` lists the field paths, each ending with `=`, and then the values of an `In(...)` rule or `true` and `false`.
- `-n` lists the namespaces, and `-f` lists the YAML files.

```shell
capstan apply Database orders --set storage.<Tab>
```

```text
storage.class=  storage.size=
```

The CLI asks your own binary for the kinds and the fields, so the completion follows your code. The first Tab after an edit rebuilds the binary.

<a name="available-flags"></a>
## Available flags

| Flag | Meaning |
|---|---|
| `-n`, `--namespace` | Namespace of the object. Defaults to the one of the kubeconfig. |
| `--set` | Set a field, such as `storage.size=20Gi`. Repeat it. |
| `--dry-run` | Print the YAML and apply nothing. |
| `--edit` | Edit the YAML in your editor. |
| `-f`, `--filename` | Apply the objects of a YAML file. |
| `--all` | With a kind, ask the optional fields too. Without a kind, apply every saved object. |
| `--save` | Also write the object under this folder. |
| `--no-wait` | Do not wait for the `Ready` condition. |
| `--timeout` | How long to wait for `Ready`. Defaults to 2 minutes. |
| `--kubeconfig`, `--context` | The cluster to use. |

To learn more, check out the guide's section on [asking why an object is not ready](development.md#asking-why-an-object-is-not-ready).
