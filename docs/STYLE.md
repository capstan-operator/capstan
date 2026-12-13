# Writing the documentation

These pages follow one fixed structure, with short sentences.

## Readers

| Group | Reader | They know |
|---|---|---|
| Getting Started | Writes a first operator | Go. Kubernetes objects at the `kubectl apply` level |
| Architecture Concepts | Has run an operator, wants to know how it works | The Getting Started pages |
| The Basics, Webhooks, Evolving the API | Works on an operator every day | The Basics |
| Digging Deeper | Needs one specific feature | The Basics |
| Upgrading | The AI coding agent, and the developer who checks it | The project |

Write for a Go developer. Never assume kubebuilder or controller-runtime. When a reader from kubebuilder needs a pointer, give it in one `> [!NOTE]`.

## Scope

- One page per feature. A task is a section of the feature page, never its own page.
- Concepts (lifecycle, services, the request) get pages in Architecture Concepts. Feature pages link to them and do not explain them again.
- No API dumps. Godoc holds the signatures. A list of options is an "Available ..." section with a table.
- Say a thing once. Link to the page and section that own it.
- `upgrade.md` is not in the index. It lists the changes of each release for the agent, oldest release first.

## Page skeleton

1. `# Title`: a noun, such as `# Resources` or `# The Request`.
2. A list of links to every H2, with each H3 indented four spaces under its H2.
3. `## Introduction`: the problem in concrete words, then the feature that solves it, then a first short example.
4. `## Configuration`, only when the feature has settings.
5. Basic use.
6. Tasks, one H3 each.
7. Advanced use.
8. `## Available ...` tables, when the feature has a list of options.
9. `## Testing` or `## Testing <thing>`: how to test what the page taught.
10. Last line: `To learn more, check out the <guide>'s section on [<section>](<page>.md#<anchor>).`, when another page goes deeper.

Put `<a name="slug"></a>` on the line before every H2 and H3. The slug is the title in lowercase, with hyphens between the words.

H4 only splits a pattern that repeats under one H3. It is not listed at the top of the page.

## Titles

- Sentence case: `## Building the objects`, not `## Building The Objects`.
- 2 to 7 words.
- A gerund for a task: Defining, Building, Reading, Writing, Using, Running, Testing, Customizing.
- A noun phrase for a thing: `## Owned objects`, `## Available rules`.
- A "where" or "what" phrase for a placement question: `## Where your startup code goes`.
- Code in a title only when the title is about that name: `## What belongs on Services`.

## Sentences

- One idea per sentence. Aim for 15 words or fewer, and never go past 25.
- Use "you" and the present tense, in the active voice: "The framework applies the objects you return."
- Use "you may" for an option and "must" only for a rule the framework enforces. Avoid "should".
- No em dashes. Use a full stop, a comma or a colon.
- Use plain words: "use", not "leverage". "Start", not "bootstrap", unless you name `bootstrap/`.
- Write names of code in backticks: `operator.Apply`, `r.Owned[appsv1.StatefulSet]()`, `bootstrap/app.go`.
- Make the framework the subject when it acts: "The framework writes the status."

## Code

- Use one running example on each page, picked for the feature. A page about polling watches DNS records, a page about exec runs a migration in a pod. Do not reuse one subject across the docs.
- Pick real operator subjects a reader knows: buckets, certificates, DNS records, static sites, databases, backups, tenants, sidecars.
- A new file is shown in full, with a path comment on line 1 and its imports:

  ```go
  // controllers/postgres/reconcile.go
  package postgres
  ```

- A change to a file shown before is a snippet with the same path comment.
- Put one to three short paragraphs between two code blocks. Explain the code after it, not before.
- Give every block a language tag: `go`, `shell`, `yaml`, `text`.
- In shell blocks, use `operator <command>`. Mention `go run . <command>` once, in installation.md.
- Every Go block must compile against the current framework, apart from the `...` placeholders.

## Notes

- Use only `> [!NOTE]` for a side fact and `> [!WARNING]` for a risk of losing data or breaking a cluster.
- Use at most two notes per page.

## Links

- Use relative links to a section: `[settings](settings.md#reading-settings)`.
- Link the first use of a concept on a page, not every use.

## Before a page is done

- Every API name on the page exists in the framework. `go test ./docs/...` checks the names.
- The page follows the skeleton. The list at the top matches the headings.
- No sentence is longer than 25 words.
