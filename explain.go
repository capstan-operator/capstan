package operator

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

const explainUsage = "explain [<kind>[/<name>]] [-n <namespace>] [-o json] [--pod=<name>] [--debug-port=8082] [--operator-namespace=<namespace>] [--kubeconfig=<file>] [--context=<name>]"

type explain struct{ opts Options }

func (explain) Name() string { return "explain" }

func (explain) Description() string { return "Say why an object is in its state" }

type explainArgs struct {
	kind, name        string
	namespace         string
	namespaceGiven    bool
	json              bool
	pod               string
	operatorNamespace string
	kubeconfig        string
	context           string
	debugPort         int
}

func parseExplainArgs(args []string) (explainArgs, error) {
	a := explainArgs{debugPort: debugPort}
	output := "text"
	var positional []string
	fs := flag.NewFlagSet("explain", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.namespace, "n", "", "")
	fs.StringVar(&a.namespace, "namespace", "", "")
	fs.StringVar(&output, "o", "text", "")
	fs.StringVar(&output, "output", "text", "")
	fs.StringVar(&a.pod, "pod", "", "")
	fs.StringVar(&a.operatorNamespace, "operator-namespace", "", "")
	fs.StringVar(&a.kubeconfig, "kubeconfig", "", "")
	fs.StringVar(&a.context, "context", "", "")
	fs.IntVar(&a.debugPort, "debug-port", debugPort, "")
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return a, flagError(fs, err, explainUsage)
		}
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "n" || f.Name == "namespace" {
				a.namespaceGiven = true
			}
		})
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	switch output {
	case "text":
	case "json":
		a.json = true
	default:
		return a, diag.Usage(fmt.Sprintf("-o %q is not supported, use json", output), explainUsage)
	}
	if len(positional) > 2 {
		return a, diag.Usage(fmt.Sprintf("unexpected argument %q", positional[2]), explainUsage)
	}
	if len(positional) > 0 {
		if kind, name, ok := strings.Cut(positional[0], "/"); ok {
			if len(positional) > 1 || kind == "" || name == "" {
				return a, diag.Usage("use <kind>/<name> or <kind> <name>", explainUsage)
			}
			a.kind, a.name = kind, name
		} else {
			a.kind = positional[0]
			if len(positional) == 2 {
				a.name = positional[1]
			}
		}
	}

	return a, nil
}

type explainSetup struct {
	dir     string
	restCfg func(a explainArgs) (*rest.Config, error)
}

func (e explain) Run(ctx context.Context, c *console.Console) error {
	return e.runWith(ctx, c, explainSetup{dir: ".", restCfg: restConfigFor})
}

func (e explain) runWith(ctx context.Context, c *console.Console, setup explainSetup) error {
	a, err := parseExplainArgs(c.Args)
	if err != nil {
		return err
	}

	return e.run(ctx, c, a, setup)
}

func (e explain) run(ctx context.Context, c *console.Console, a explainArgs, setup explainSetup) error {
	kinds, err := explainKindsOf(e.opts)
	if err != nil {
		return err
	}
	if len(kinds) == 0 {
		return errors.New("the operator has no controller, nothing to explain")
	}
	if (a.kind == "" || a.name == "") && c.Input == nil {
		return diag.Usage("explain needs a kind and a name when there is no terminal to ask", explainUsage)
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
	if _, dev := source.(*devSource); dev && a.kubeconfig == "" {
		if path := filepath.Join(setup.dir, "bin", "dev", "kubeconfig"); fileExists(path) {
			a.kubeconfig = path
		}
	}

	namespace, name := a.namespace, a.name
	if name == "" {
		namespace, name, err = pickSubject(ctx, c, source, kind, a)
		if err != nil {
			return err
		}
	} else if namespace == "" && kind.Namespaced {
		namespace = defaultNamespace(a)
	}
	found, err := source.Explain(ctx, kind, namespace, name)
	if err != nil {
		return fmt.Errorf("%s %s: %w", kind.Kind, subjectLabel(namespace, name), err)
	}
	if a.json {
		return printExplainJSON(c, source.Describe(), found)
	}
	renderExplanation(c, source.Describe(), found)

	return nil
}

func (e explain) pickKind(ctx context.Context, c *console.Console, kinds []explainKind, word string) (explainKind, error) {
	if word != "" {
		return resolveExplainKind(kinds, word)
	}
	items := make([]console.Item[string], len(kinds))
	for i, k := range kinds {
		items[i] = console.Item[string]{Value: k.qualified(), Label: k.Kind, Hint: k.qualified()}
	}
	picked, err := c.Select(ctx, "Which kind?", items, console.Searchable())
	if err != nil {
		return explainKind{}, err
	}
	i := slices.IndexFunc(kinds, func(k explainKind) bool { return k.qualified() == picked })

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
		return "", "", fmt.Errorf("the operator has not reconciled any %s yet", kind.Kind)
	}
	type ref struct{ namespace, name string }
	items := make([]console.Item[ref], len(subjects))
	for i, s := range subjects {
		items[i] = console.Item[ref]{Value: ref{s.Namespace, s.Name}, Label: subjectLabel(s.Namespace, s.Name), Hint: readyHint(s)}
	}
	picked, err := c.Select(ctx, "Which "+kind.Kind+"?", items, console.Searchable())

	return picked.namespace, picked.name, err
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

func (e explain) openSource(ctx context.Context, c *console.Console, a explainArgs, setup explainSetup) (explainSource, error) {
	dev, err := openDevSource(ctx, setup.dir)
	if err == nil {
		return dev, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		c.Warnf("ignoring %s: %v", devHealthFile, err)
	}
	cfg, err := setup.restCfg(a)
	if err != nil {
		if d, ok := errors.AsType[*diag.Diagnostic](err); ok {
			d.Notes = append([]string{"no operator runs from `capstan dev`, so explain asks the operator in the cluster"}, d.Notes...)

			return nil, d
		}

		return nil, fmt.Errorf("no local operator from the dev command, and no cluster to ask: %w", err)
	}
	identity := identityOf(e.opts)
	target := clusterTarget{namespace: cmpOr(a.operatorNamespace, identity.namespace), lease: e.opts.Name, app: e.opts.Name, pod: a.pod, debugPort: a.debugPort}

	return openClusterSource(ctx, cfg, target)
}

func restConfigFor(a explainArgs) (*rest.Config, error) {
	cfg, err := kubeconfigFor(a).ClientConfig()
	if err != nil {
		return nil, diag.NoCluster(err, true)
	}

	return cfg, nil
}

func kubeconfigFor(a explainArgs) clientcmd.ClientConfig {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if a.kubeconfig != "" {
		rules = &clientcmd.ClientConfigLoadingRules{ExplicitPath: a.kubeconfig}
	}

	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: a.context})
}

func defaultNamespace(a explainArgs) string {
	namespace, _, err := kubeconfigFor(a).Namespace()
	if err != nil || namespace == "" {
		return "default"
	}

	return namespace
}

func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}

	return ""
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
