package operator

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/yaml"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
)

type apply struct{ opts Options }

func (apply) Name() string { return "apply" }

func (apply) Description() string { return "Create or update an object of one of your kinds" }

func (a apply) Run(ctx context.Context, c *console.Console) error { return runBuiltin(ctx, c, a) }

type applyFlags struct {
	namespace string
	set       []string
	dryRun    bool
	edit      bool
	noWait    bool
	all       bool
	file      string
	save      string
	timeout   time.Duration
	clusterFlags
}

func (a apply) command(ctx context.Context, c *console.Console) *cobra.Command {
	return a.commandWith(ctx, c, clusterSetup{dir: ".", restCfg: restConfigFor})
}

func (a apply) commandWith(ctx context.Context, c *console.Console, setup clusterSetup) *cobra.Command {
	var f applyFlags
	cmd := &cobra.Command{
		Use:   "apply [<kind> [<name>]]",
		Short: a.Description(),
		Long: `Create or update an object from a form that follows the schema of its kind.
The form asks the fields that have no default. Without a terminal, give every field with --set.
A saved copy of each applied object lives in bin/apis, so you can apply it again.`,
		Example: `  capstan apply
  capstan apply Postgres orders --set replicas=3 --set storage.size=20Gi
  capstan apply Postgres orders --edit
  capstan apply -f orders.yaml
  capstan apply --all`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.run(ctx, c, f, args, setup)
		},
		ValidArgsFunction: a.completeArgs(&f, setup),
	}
	fs := cmd.Flags()
	fs.StringVarP(&f.namespace, "namespace", "n", "", "namespace of the object, defaults to the one of the kubeconfig")
	fs.StringArrayVar(&f.set, "set", nil, "set a field, such as replicas=3, storage.size=20Gi, databases[0].name=orders or labels.team=db")
	fs.BoolVar(&f.dryRun, "dry-run", false, "print the YAML and apply nothing")
	fs.BoolVar(&f.edit, "edit", false, "edit the YAML in $EDITOR, each field has a comment")
	fs.BoolVar(&f.noWait, "no-wait", false, "do not wait for the Ready condition")
	fs.BoolVar(&f.all, "all", false, "with a kind, ask the optional fields too, without one, apply every saved object")
	fs.StringVarP(&f.file, "filename", "f", "", "apply the objects of a YAML file after validating them")
	fs.StringVar(&f.save, "save", "", "also write the object under this folder, such as samples")
	fs.DurationVar(&f.timeout, "timeout", 2*time.Minute, "how long to wait for the Ready condition")
	f.declare(fs)
	a.completeFlags(cmd, &f, setup)

	return cmd
}

func (a apply) runWith(ctx context.Context, c *console.Console, setup clusterSetup) error {
	root := newRoot(ctx, c, nil)
	root.AddCommand(a.commandWith(ctx, c, setup))
	root.SetArgs(append([]string{a.Name()}, c.Args...))

	return root.ExecuteContext(ctx)
}

func (a apply) run(ctx context.Context, c *console.Console, f applyFlags, args []string, setup clusterSetup) error {
	kinds, err := applyKindsOf(a.opts, f.edit || len(args) == 0 && c.Input != nil)
	if err != nil {
		return err
	}
	if len(kinds) == 0 {
		return &diag.Diagnostic{
			Message: "the operator has no kind to apply",
			Helps:   []string{"run `capstan make:resource <Name>` to create a resource"},
		}
	}
	r := &applyRun{c: c, flags: f, setup: setup, kinds: kinds, interactive: c.Input != nil}
	if r.interactive {
		rail := ui.StartRail(c)
		defer rail.Close()
	}
	switch {
	case f.file != "":
		return r.files(ctx)
	case f.all && len(args) == 0:
		return r.saved(ctx)
	}

	return r.one(ctx, args)
}

type applyRun struct {
	c           *console.Console
	flags       applyFlags
	setup       clusterSetup
	kinds       []applyKind
	cluster     *applyCluster
	interactive bool
}

type applyTarget struct {
	kind      applyKind
	namespace string
	name      string

	labels      map[string]any
	annotations map[string]any
}

func (t applyTarget) label() string { return t.kind.Kind + " " + subjectLabel(t.namespace, t.name) }

func (t applyTarget) object(spec map[string]any) map[string]any {
	meta := map[string]any{"name": t.name}
	if t.kind.Namespaced && t.namespace != "" {
		meta["namespace"] = t.namespace
	}
	if len(t.labels) > 0 {
		meta["labels"] = t.labels
	}
	if len(t.annotations) > 0 {
		meta["annotations"] = t.annotations
	}

	return map[string]any{"apiVersion": t.kind.apiVersion(), "kind": t.kind.Kind, "metadata": meta, "spec": spec}
}

func (r *applyRun) connect() error {
	if r.cluster != nil {
		return nil
	}
	cfg, err := r.setup.restCfg(r.flags.clusterFlags)
	if err != nil {
		return err
	}
	cl, err := newApplyCluster(cfg)
	if err != nil {
		return diag.Cluster(err, true)
	}
	r.cluster = &cl

	return nil
}

func (r *applyRun) note(format string, args ...any) {
	if ui.Current() != nil {
		ui.Infof(r.c, format, args...)
		return
	}
	r.c.Infof(format, args...)
}

func (r *applyRun) savedDir() string { return filepath.Join(r.setup.dir, savedRoot) }

func (r *applyRun) pickKind(ctx context.Context, args []string) (applyKind, error) {
	if len(args) > 0 {
		return resolveKind(r.kinds, args[0], "apply")
	}
	if !r.interactive {
		return applyKind{}, diag.Usage("apply needs a kind when there is no terminal to ask", "capstan apply <kind> <name> --set <field>=<value>")
	}
	choices := make([]ui.Choice, len(r.kinds))
	for i, k := range r.kinds {
		choices[i] = ui.Choice{Label: k.Kind, Hint: k.Description}
	}
	picked, err := ui.Select(ctx, r.c, "Which kind?", choices, 0)
	if err != nil {
		return applyKind{}, err
	}

	return r.kinds[picked], nil
}

func (r *applyRun) pickName(ctx context.Context, kind applyKind, args []string) (string, error) {
	if len(args) > 1 {
		return args[1], nameProblem(args[1])
	}
	if !r.interactive {
		return "", diag.Usage("apply needs a name when there is no terminal to ask", "capstan apply "+kind.Kind+" <name> --set <field>=<value>")
	}

	return ui.Ask(ctx, r.c, ui.Question{
		Title:       "Name of the " + kind.Kind,
		Placeholder: strings.ToLower(kind.Kind),
		Check: func(name string) error {
			if name == "" {
				return errors.New("a name is required")
			}

			return nameProblem(name)
		},
	})
}

func nameProblem(name string) error {
	if problems := validation.IsDNS1123Subdomain(name); len(problems) > 0 {
		return fmt.Errorf("%q is not a valid name: %s", name, problems[0])
	}

	return nil
}

func (r *applyRun) namespaceOf(kind applyKind) string {
	switch {
	case !kind.Namespaced:
		return ""
	case r.flags.namespace != "":
		return r.flags.namespace
	}

	return defaultNamespace(r.flags.clusterFlags)
}

type applyStart struct {
	spec  map[string]any
	reuse bool
}

func (r *applyRun) start(ctx context.Context, t applyTarget) (applyStart, error) {
	if err := r.connect(); err != nil && !r.flags.dryRun {
		return applyStart{}, err
	}
	if r.cluster != nil {
		existing, err := r.cluster.get(ctx, t.kind, t.namespace, t.name)
		switch {
		case err != nil && !r.flags.dryRun:
			return applyStart{}, diag.Cluster(err, true)
		case existing != nil:
			spec, _, _ := unstructured.NestedMap(existing.Object, "spec")
			r.note("%s exists, the answers start from what the cluster has", t.label())

			return applyStart{spec: spec}, nil
		}
	}
	saved, found, err := loadSaved(r.savedDir(), t.kind, t.name)
	if err != nil || !found {
		return applyStart{spec: map[string]any{}}, err
	}
	spec, _ := saved["spec"].(map[string]any)
	reuse := true
	if r.interactive {
		if reuse, err = ui.Confirm(ctx, r.c, "Reuse "+t.name+" from last time?", true); err != nil {
			return applyStart{}, err
		}
	}
	if !reuse {
		return applyStart{spec: map[string]any{}}, nil
	}

	return applyStart{spec: spec, reuse: true}, nil
}

func (r *applyRun) one(ctx context.Context, args []string) error {
	kind, err := r.pickKind(ctx, args)
	if err != nil {
		return err
	}
	name, err := r.pickName(ctx, kind, args)
	if err != nil {
		return err
	}
	target := applyTarget{kind: kind, namespace: r.namespaceOf(kind), name: name}
	begin, err := r.start(ctx, target)
	if err != nil {
		return err
	}
	set := newSetter(kind.spec(), begin.spec)
	if err := set.applyAll(kind.Kind, r.flags.set); err != nil {
		return err
	}
	begin.spec = set.obj
	spec, err := r.compose(ctx, target, begin, set.given)
	if err != nil {
		return err
	}

	return r.deliver(ctx, target, spec, singleReport{})
}

func (r *applyRun) compose(ctx context.Context, t applyTarget, begin applyStart, given map[string]bool) (map[string]any, error) {
	f := &form{c: r.c, all: r.flags.all && !begin.reuse, given: given}
	spec := begin.spec
	var err error
	switch {
	case r.flags.edit:
		spec, err = r.edit(ctx, t, spec)
	case r.interactive && !begin.reuse:
		spec, err = f.fill(ctx, t.kind.spec(), spec)
	}
	if err != nil {
		return nil, err
	}

	return r.settle(ctx, t, spec, f)
}

func (r *applyRun) edit(ctx context.Context, t applyTarget, spec map[string]any) (map[string]any, error) {
	if !r.interactive {
		return nil, &diag.Diagnostic{Message: "--edit needs a terminal", Helps: []string{"use --set <field>=<value>, or write a file and run `capstan apply -f <file>`"}}
	}
	schema, err := newObjectSchema(t.kind.Schema)
	if err != nil {
		return nil, err
	}
	for {
		edited, err := editInEditor(ctx, editorYAML(t.kind, t.namespace, t.name, spec))
		if err != nil {
			return nil, err
		}
		if spec, err = specOfYAML(edited); err != nil {
			return nil, &diag.Diagnostic{Message: "the edited YAML is not valid", Cause: err}
		}
		errs := schema.validate(ctx, t.object(spec))
		if len(errs) == 0 {
			return spec, nil
		}
		errs = slices.Clone(errs)
		sortByField(errs)
		for _, e := range errs {
			ui.Warnf(r.c, "%s", describeFailure(e))
		}
		again, err := ui.Confirm(ctx, r.c, "Edit again?", true)
		if err != nil || !again {
			return nil, errors.Join(err, invalidError(t, errs))
		}
	}
}

const maxRepairs = 12

func (r *applyRun) settle(ctx context.Context, t applyTarget, spec map[string]any, f *form) (map[string]any, error) {
	schema, err := newObjectSchema(t.kind.Schema)
	if err != nil {
		return nil, err
	}
	for range maxRepairs {
		errs := schema.validate(ctx, t.object(spec))
		if len(errs) == 0 {
			return spec, nil
		}
		if !r.interactive {
			return nil, invalidError(t, errs)
		}
		errs = slices.Clone(errs)
		sortByField(errs)
		for _, e := range errs {
			ui.Warnf(r.c, "%s", describeFailure(e))
			if spec, err = f.repair(ctx, t.kind.spec(), spec, e); err != nil {
				return nil, err
			}
		}
	}

	return nil, invalidError(t, schema.validate(ctx, t.object(spec)))
}

func invalidError(t applyTarget, errs field.ErrorList) *diag.Diagnostic {
	d := &diag.Diagnostic{Message: t.label() + " is not valid"}
	errs = slices.Clone(errs)
	sortByField(errs)
	for _, e := range errs {
		d.Notes = append(d.Notes, describeFailure(e))
		if e.Type == field.ErrorTypeRequired {
			d.Helps = append(d.Helps, "add --set "+strings.TrimPrefix(e.Field, "spec.")+"=<value>")
		}
	}

	return d
}

type deliveryReport interface {
	dryRun(data []byte) []byte
	applied(task *ui.Task, label string)
	saveFailed(task *ui.Task)
	notWaited(task *ui.Task, label string)
	readyTask(c *console.Console, applied *ui.Task) *ui.Task
	readyDone(ready *ui.Task, label string)
}

type singleReport struct{}

func (singleReport) dryRun(data []byte) []byte { return data }

func (singleReport) applied(task *ui.Task, label string) { task.DoneAs("Applied " + label) }

func (singleReport) saveFailed(*ui.Task) {}

func (singleReport) notWaited(*ui.Task, string) {}

func (singleReport) readyTask(c *console.Console, _ *ui.Task) *ui.Task { return ui.Begin(c, "Ready") }

func (singleReport) readyDone(ready *ui.Task, _ string) { ready.Done() }

type combinedReport struct{}

func (combinedReport) dryRun(data []byte) []byte { return append([]byte("---\n"), data...) }

func (combinedReport) applied(*ui.Task, string) {}

func (combinedReport) saveFailed(task *ui.Task) { task.Fail() }

func (combinedReport) notWaited(task *ui.Task, label string) { task.DoneAs("Applied " + label) }

func (combinedReport) readyTask(_ *console.Console, applied *ui.Task) *ui.Task { return applied }

func (combinedReport) readyDone(ready *ui.Task, label string) { ready.DoneAs(label) }

func (r *applyRun) deliver(ctx context.Context, t applyTarget, spec map[string]any, report deliveryReport) error {
	object := t.object(spec)
	if r.flags.dryRun {
		data, err := yaml.Marshal(object)
		if err != nil {
			return err
		}
		_, err = r.c.Stdout().Write(report.dryRun(data))

		return err
	}
	if err := r.connect(); err != nil {
		return err
	}
	label := t.label()
	task := ui.Begin(r.c, "Apply "+label)
	if err := r.cluster.apply(ctx, &unstructured.Unstructured{Object: runtime.DeepCopyJSON(object)}); err != nil {
		task.Fail()

		return &diag.Diagnostic{Message: "cannot apply " + label, Cause: err}
	}
	report.applied(task, label)
	if err := r.save(t, object); err != nil {
		report.saveFailed(task)

		return err
	}
	if r.flags.noWait {
		report.notWaited(task, label)

		return nil
	}

	return r.await(ctx, t, task, report)
}

func (r *applyRun) save(t applyTarget, object map[string]any) error {
	dirs := []string{r.savedDir()}
	if r.flags.save != "" {
		dirs = append(dirs, r.flags.save)
	}
	for _, dir := range dirs {
		if err := writeObjectFile(savedPath(dir, t.kind, t.name), object); err != nil {
			return err
		}
	}

	return nil
}

func (r *applyRun) await(ctx context.Context, t applyTarget, applied *ui.Task, report deliveryReport) error {
	ready := report.readyTask(r.c, applied)
	state, err := r.cluster.waitReady(ctx, t.kind, t.namespace, t.name, r.flags.timeout)
	switch {
	case err != nil:
		ready.Warn(fmt.Sprintf("%s did not become ready", t.label()))
		ui.Warnf(r.c, "%s", describeState(state))

		return notReadyDiagnostic(t.kind, t.name, state, err)
	case state.failed:
		ready.Fail()
		ui.Errorf(r.c, "%s", describeState(state))

		return notReadyDiagnostic(t.kind, t.name, state, errNotReady)
	}
	report.readyDone(ready, t.label())

	return nil
}

func describeState(state readyState) string {
	switch {
	case state.reason == "":
		return "the object has no Ready condition yet"
	case state.message == "":
		return state.reason
	}

	return state.reason + ": " + state.message
}

func (r *applyRun) files(ctx context.Context) error {
	docs, err := readDocuments(r.flags.file)
	if err != nil {
		return err
	}

	return r.each(ctx, docs)
}

func (r *applyRun) saved(ctx context.Context) error {
	found := listSaved(r.savedDir(), r.kinds)
	if len(found) == 0 {
		return &diag.Diagnostic{
			Message: "no saved object in " + r.savedDir(),
			Helps:   []string{"run `capstan apply <kind> <name>` once, it saves the object there"},
		}
	}
	docs := make([]map[string]any, 0, len(found))
	for _, s := range found {
		doc, err := readObjectFile(s.path)
		if err != nil {
			return &diag.Diagnostic{Message: "cannot read " + s.path, Cause: err}
		}
		docs = append(docs, doc)
	}

	return r.each(ctx, docs)
}

func (r *applyRun) each(ctx context.Context, docs []map[string]any) error {
	var failed []string
	for _, doc := range docs {
		t, spec, err := r.targetOf(doc)
		if err == nil {
			err = r.applyDocument(ctx, t, spec)
		}
		if err != nil {
			failed = append(failed, docLabel(doc))
			if len(docs) == 1 {
				return err
			}
			diag.Render(r.c.Stderr(), err, false)
		}
	}
	if len(failed) > 0 {
		return &diag.Diagnostic{Message: fmt.Sprintf("%d of %d objects failed: %s", len(failed), len(docs), strings.Join(failed, ", "))}
	}

	return nil
}

func docLabel(doc map[string]any) string {
	kind, _ := doc["kind"].(string)
	name, _, _ := unstructured.NestedString(doc, "metadata", "name")

	return kind + " " + name
}

func (r *applyRun) targetOf(doc map[string]any) (applyTarget, map[string]any, error) {
	kindName, _ := doc["kind"].(string)
	if kindName == "" {
		return applyTarget{}, nil, &diag.Diagnostic{Message: "an object has no kind", Helps: []string{"start the object with apiVersion and kind"}}
	}
	i := slices.IndexFunc(r.kinds, func(k applyKind) bool {
		apiVersion, _ := doc["apiVersion"].(string)
		group, _, _ := strings.Cut(apiVersion, "/")
		return k.Kind == kindName && group == k.Group
	})
	if i < 0 {
		return applyTarget{}, nil, unknownKind(kindName, r.kinds, "apply")
	}
	kind := r.kinds[i]
	name, _, _ := unstructured.NestedString(doc, "metadata", "name")
	if err := nameProblem(name); err != nil {
		return applyTarget{}, nil, &diag.Diagnostic{Message: "an object of kind " + kindName + " has no valid name", Cause: err}
	}
	namespace, _, _ := unstructured.NestedString(doc, "metadata", "namespace")
	if namespace == "" {
		namespace = r.namespaceOf(kind)
	}
	spec, _ := doc["spec"].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
	}

	labels, _, _ := unstructured.NestedMap(doc, "metadata", "labels")
	annotations, _, _ := unstructured.NestedMap(doc, "metadata", "annotations")

	return applyTarget{kind: kind, namespace: namespace, name: name, labels: labels, annotations: annotations}, spec, nil
}

func (r *applyRun) applyDocument(ctx context.Context, t applyTarget, spec map[string]any) error {
	schema, err := newObjectSchema(t.kind.Schema)
	if err != nil {
		return err
	}
	before := runtime.DeepCopyJSON(spec)
	probe := map[string]any{"spec": spec}
	schema.prune(probe)
	if spec, _ = probe["spec"].(map[string]any); spec == nil {
		spec = map[string]any{}
	}
	if dropped := droppedPaths(before, spec, ""); len(dropped) > 0 {
		ui.Warnf(r.c, "%s: dropped %s, the schema does not have them", t.label(), strings.Join(dropped, ", "))
	}
	if spec, err = r.settle(ctx, t, spec, &form{c: r.c}); err != nil {
		return err
	}

	return r.deliver(ctx, t, spec, combinedReport{})
}

func droppedPaths(before, after map[string]any, prefix string) []string {
	var dropped []string
	for key, value := range before {
		kept, ok := after[key]
		switch {
		case !ok:
			dropped = append(dropped, prefix+key)
		case isMap(value) && isMap(kept):
			dropped = append(dropped, droppedPaths(value.(map[string]any), kept.(map[string]any), prefix+key+".")...)
		}
	}
	slices.Sort(dropped)

	return dropped
}

func isMap(v any) bool {
	_, ok := v.(map[string]any)

	return ok
}

func sortByField(errs []*field.Error) {
	slices.SortStableFunc(errs, func(a, b *field.Error) int { return strings.Compare(a.Field, b.Field) })
}
