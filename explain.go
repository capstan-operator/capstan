package operator

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
)

type explain struct{ opts Options }

func (explain) Name() string { return "explain" }

func (explain) Description() string { return "Explain why an object is in its state" }

type explainArgs struct {
	kind, name        string
	namespace         string
	namespaceGiven    bool
	json              bool
	pod               string
	operatorNamespace string
	clusterFlags
	debugPort      int
	debugPortGiven bool
	usage          string
}

func (e explain) command(ctx context.Context, c *console.Console) *cobra.Command {
	return e.commandWith(ctx, c, clusterSetup{dir: ".", restCfg: restConfigFor})
}

func (e explain) commandWith(ctx context.Context, c *console.Console, setup clusterSetup) *cobra.Command {
	var a explainArgs
	cmd := explainCommand(&a)
	cmd.Short = e.Description()
	cmd.RunE = func(*cobra.Command, []string) error {
		return e.run(ctx, c, a, setup)
	}

	return cmd
}

func explainCommand(a *explainArgs) *cobra.Command {
	output := "text"
	cmd := &cobra.Command{
		Use: "explain [<kind>[/<name>]]",
		Long: `Ask the operator why an object is in its state.
Without a kind or a name, ask for them on a terminal.`,
		Example: `  capstan explain
  capstan explain greeting/jing
  capstan explain greeting/jing --namespace=team-a --output=json`,
		Args: func(cmd *cobra.Command, args []string) error {
			return a.read(cmd, args, output)
		},
	}
	fs := cmd.Flags()
	fs.StringVarP(&a.namespace, "namespace", "n", "", "namespace of the object, defaults to the one of the kubeconfig")
	fs.StringVarP(&output, "output", "o", "text", "output format, text or json")
	fs.StringVar(&a.pod, "pod", "", "operator pod to ask, defaults to the leader")
	fs.StringVar(&a.operatorNamespace, "operator-namespace", "", "namespace of the operator pods")
	a.declare(fs)
	fs.IntVar(&a.debugPort, "debug-port", debugPort, "port of the explain endpoints of the operator")

	return cmd
}

func (a *explainArgs) read(cmd *cobra.Command, positional []string, output string) error {
	usage := usageOf(cmd)
	a.usage = usage
	a.namespaceGiven = cmd.Flags().Changed("namespace")
	a.debugPortGiven = cmd.Flags().Changed("debug-port")
	switch output {
	case "text":
	case "json":
		a.json = true
	default:
		return diag.Usage(fmt.Sprintf("-o %q is not supported, use json", output), usage)
	}
	if len(positional) > 2 {
		return diag.Usage(fmt.Sprintf("unexpected argument %q", positional[2]), usage)
	}
	if len(positional) > 0 {
		if kind, name, ok := strings.Cut(positional[0], "/"); ok {
			if len(positional) > 1 || kind == "" || name == "" {
				return diag.Usage("use <kind>/<name> or <kind> <name>", usage)
			}
			a.kind, a.name = kind, name
		} else {
			a.kind = positional[0]
			if len(positional) == 2 {
				a.name = positional[1]
			}
		}
	}

	return nil
}

func parseExplainArgs(args []string) (explainArgs, error) {
	a := explainArgs{debugPort: debugPort}
	err := parseOnly(explainCommand(&a), args)

	return a, err
}

type clusterSetup struct {
	dir     string
	restCfg func(clusterFlags) (*rest.Config, error)
}

type clusterFlags struct {
	kubeconfig string
	context    string
}

func (f *clusterFlags) declare(fs *pflag.FlagSet) {
	fs.StringVar(&f.kubeconfig, "kubeconfig", "", "kubeconfig file to read the cluster from")
	fs.StringVar(&f.context, "context", "", "context of the kubeconfig")
}

func (e explain) Run(ctx context.Context, c *console.Console) error { return runBuiltin(ctx, c, e) }

func (e explain) runWith(ctx context.Context, c *console.Console, setup clusterSetup) error {
	root := newRoot(ctx, c, nil)
	root.AddCommand(e.commandWith(ctx, c, setup))
	root.SetArgs(append([]string{e.Name()}, c.Args...))

	return root.ExecuteContext(ctx)
}

func (e explain) run(ctx context.Context, c *console.Console, a explainArgs, setup clusterSetup) error {
	kinds, err := explainKindsOf(e.opts)
	if err != nil {
		return err
	}
	if err := checkExplainable(c, a, kinds); err != nil {
		return err
	}
	kind, err := e.pickKind(ctx, c, kinds, a.kind)
	if err != nil {
		return err
	}
	if !kind.Namespaced {
		a.namespace = ""
	}

	source, err := e.openSource(ctx, c, a, setup)
	if err != nil {
		return err
	}
	defer source.Close()
	a.kubeconfig = devKubeconfig(source, a, setup)

	namespace, name, err := explainSubject(ctx, c, source, kind, a)
	if err != nil {
		return err
	}
	found, err := source.Explain(ctx, kind, namespace, name)
	if err != nil {
		return &diag.Diagnostic{
			Message: fmt.Sprintf("cannot explain %s %s", kind.Kind, subjectLabel(namespace, name)),
			Cause:   err,
			Helps:   []string{fmt.Sprintf("run `capstan explain %s` to pick one of the objects the operator reconciled", kind.Kind)},
		}
	}
	if a.json {
		return printExplainJSON(c, source.Describe(), found)
	}
	renderExplanation(c, source.Describe(), found)

	return nil
}

func checkExplainable(c *console.Console, a explainArgs, kinds []explainKind) error {
	if len(kinds) == 0 {
		return &diag.Diagnostic{
			Message: "the operator has no controller, nothing to explain",
			Helps:   []string{"run `capstan make:resource <Name>` to create a resource and its controller"},
		}
	}
	if (a.kind == "" || a.name == "") && c.Input == nil {
		return diag.Usage("explain needs a kind and a name when there is no terminal to ask", a.usage)
	}

	return nil
}

func devKubeconfig(source explainSource, a explainArgs, setup clusterSetup) string {
	if _, dev := source.(*devSource); !dev || a.kubeconfig != "" {
		return a.kubeconfig
	}
	path := filepath.Join(setup.dir, "bin", "dev", "kubeconfig")
	if _, err := os.Stat(path); err == nil {
		return path
	}

	return a.kubeconfig
}

func explainSubject(ctx context.Context, c *console.Console, source explainSource, kind explainKind, a explainArgs) (string, string, error) {
	if a.name == "" {
		return pickSubject(ctx, c, source, kind, a)
	}
	if a.namespace == "" && kind.Namespaced {
		return defaultNamespace(a.clusterFlags), a.name, nil
	}

	return a.namespace, a.name, nil
}

func (e explain) pickKind(ctx context.Context, c *console.Console, kinds []explainKind, word string) (explainKind, error) {
	if word != "" {
		return resolveKind(kinds, word, "explain")
	}
	choices := make([]ui.Choice, len(kinds))
	for i, k := range kinds {
		choices[i] = ui.Choice{Label: k.Kind, Hint: k.qualified()}
	}
	i, err := ui.Select(ctx, c, "Which kind?", choices, 0, console.Searchable())
	if err != nil {
		return explainKind{}, err
	}

	return kinds[i], nil
}

func pickSubject(ctx context.Context, c *console.Console, source explainSource, kind explainKind, a explainArgs) (string, string, error) {
	list, err := source.Subjects(ctx, kind)
	if err != nil {
		return "", "", err
	}
	subjects := list.Subjects
	if a.namespaceGiven {
		subjects = slices.DeleteFunc(slices.Clone(subjects), func(s TraceSubject) bool { return s.Namespace != a.namespace })
	}
	if len(subjects) == 0 {
		return "", "", &diag.Diagnostic{
			Message: fmt.Sprintf("the operator has not reconciled any %s yet", kind.Kind),
			Helps:   []string{fmt.Sprintf("create a %s in the cluster, then run `capstan explain %s` again", kind.Kind, kind.Kind)},
		}
	}
	choices := make([]ui.Choice, len(subjects))
	for i, s := range subjects {
		choices[i] = ui.Choice{Label: subjectLabel(s.Namespace, s.Name), Hint: readyHint(s)}
	}
	i, err := ui.Select(ctx, c, "Which "+kind.Kind+"?", choices, 0, console.Searchable())
	if err != nil {
		return "", "", err
	}

	return subjects[i].Namespace, subjects[i].Name, nil
}

func readyHint(s TraceSubject) string {
	if s.ReadyStatus == "" {
		return "no Ready condition"
	}

	return "Ready=" + s.ReadyStatus + " " + s.ReadyReason
}

func subjectLabel(namespace, name string) string {
	if namespace == "" {
		return name
	}

	return namespace + "/" + name
}

func (e explain) openSource(ctx context.Context, c *console.Console, a explainArgs, setup clusterSetup) (explainSource, error) {
	if !a.asksTheCluster() {
		if local, err := e.openLocalSource(ctx, c, a, setup); local != nil || err != nil {
			return local, err
		}
	}
	cfg, err := setup.restCfg(a.clusterFlags)
	if err != nil {
		if d, ok := errors.AsType[*diag.Diagnostic](err); ok {
			d.Notes = append([]string{"no operator runs from `capstan dev`, so explain asks the operator in the cluster"}, d.Notes...)

			return nil, d
		}

		return nil, fmt.Errorf("no local operator from the dev command, and no cluster to ask: %w", err)
	}
	identity := identityOf(e.opts)
	target := clusterTarget{namespace: cmp.Or(a.operatorNamespace, identity.namespace), lease: e.opts.Name, app: e.opts.Name, pod: a.pod, debugPort: a.debugPort}

	return openClusterSource(ctx, cfg, target)
}

func (a explainArgs) asksTheCluster() bool {
	return a.context != "" || a.kubeconfig != "" || a.pod != "" || a.operatorNamespace != ""
}

func (e explain) openLocalSource(ctx context.Context, c *console.Console, a explainArgs, setup clusterSetup) (explainSource, error) {
	if a.debugPortGiven {
		if local, err := probeLocalSource(ctx, a.debugPort, "the local operator of `run --local`"); err == nil {
			return local, nil
		}
	}
	dev, err := openDevSource(ctx, setup.dir)
	if err == nil {
		return dev, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		c.Warnf("ignoring %s: %v", devHealthFile, err)
	}

	return nil, nil
}

func restConfigFor(a clusterFlags) (*rest.Config, error) {
	cfg, err := kubeconfigFor(a).ClientConfig()
	if err != nil {
		return nil, diag.Cluster(err, true)
	}

	return cfg, nil
}

func kubeconfigFor(a clusterFlags) clientcmd.ClientConfig {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if a.kubeconfig != "" {
		rules = &clientcmd.ClientConfigLoadingRules{ExplicitPath: a.kubeconfig}
	}

	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: a.context})
}

func defaultNamespace(a clusterFlags) string {
	namespace, _, err := kubeconfigFor(a).Namespace()
	if err != nil || namespace == "" {
		return "default"
	}

	return namespace
}

type explainJSON struct {
	Source string `json:"source"`
	Explanation
}

func printExplainJSON(c *console.Console, source string, found Explanation) error {
	data, err := json.MarshalIndent(explainJSON{Source: source, Explanation: found}, "", "  ")
	if err != nil {
		return err
	}
	c.Line(string(data))

	return nil
}
