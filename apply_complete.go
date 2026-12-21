package operator

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/client-go/rest"
)

var completionTimeout = 5 * time.Second

func withTimeout(cfg *rest.Config) *rest.Config {
	limited := rest.CopyConfig(cfg)
	limited.Timeout = completionTimeout

	return limited
}

func (a apply) kindFor(args []string) (applyKind, bool) {
	if len(args) == 0 {
		return applyKind{}, false
	}
	kinds, err := applyKindsOf(a.opts, false)
	if err != nil {
		return applyKind{}, false
	}
	kind, err := resolveKind(kinds, args[0], "apply")

	return kind, err == nil
}

func (a apply) completeArgs(f *applyFlags, setup clusterSetup) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		switch len(args) {
		case 0:
			return a.completeKinds(), cobra.ShellCompDirectiveNoFileComp
		case 1:
			return a.completeNames(cmd.Context(), f, setup, args[0]), cobra.ShellCompDirectiveNoFileComp
		}

		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

func (a apply) completeKinds() []cobra.Completion {
	kinds, err := applyKindsOf(a.opts, true)
	if err != nil {
		return nil
	}
	out := make([]cobra.Completion, len(kinds))
	for i, k := range kinds {
		out[i] = cobra.CompletionWithDesc(k.Kind, k.Description)
	}

	return out
}

func (a apply) completeNames(ctx context.Context, f *applyFlags, setup clusterSetup, word string) []cobra.Completion {
	kind, ok := a.kindFor([]string{word})
	if !ok {
		return nil
	}
	names := savedNames(setup.dir+"/"+savedRoot, kind)
	ctx, cancel := context.WithTimeout(ctx, completionTimeout)
	defer cancel()
	if cfg, err := setup.restCfg(f.clusterFlags); err == nil {
		cfg = withTimeout(cfg)
		if cl, err := newApplyCluster(cfg); err == nil {
			namespace := f.namespace
			if namespace == "" && kind.Namespaced {
				namespace = defaultNamespace(f.clusterFlags)
			}
			if live, err := cl.names(ctx, kind, namespace); err == nil {
				names = append(names, live...)
			}
		}
	}
	slices.Sort(names)

	out := make([]cobra.Completion, 0, len(names))
	for _, name := range slices.Compact(names) {
		out = append(out, cobra.Completion(name))
	}

	return out
}

func (a apply) completeFlags(cmd *cobra.Command, f *applyFlags, setup clusterSetup) {
	_ = cmd.RegisterFlagCompletionFunc("set", func(_ *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		kind, ok := a.kindFor(args)
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		return completeSet(kind.spec(), toComplete), cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
	})
	_ = cmd.RegisterFlagCompletionFunc("namespace", func(c *cobra.Command, _ []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		cfg, err := setup.restCfg(f.clusterFlags)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		cl, err := newApplyCluster(withTimeout(cfg))
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel := context.WithTimeout(c.Context(), completionTimeout)
		defer cancel()
		names, _ := cl.namespaces(ctx)
		out := make([]cobra.Completion, len(names))
		for i, n := range names {
			out[i] = cobra.Completion(n)
		}

		return out, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("filename", func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return []cobra.Completion{"yaml", "yml", "json"}, cobra.ShellCompDirectiveFilterFileExt
	})
	_ = cmd.RegisterFlagCompletionFunc("save", func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return nil, cobra.ShellCompDirectiveFilterDirs
	})
}

func completeSet(spec *node, toComplete string) []cobra.Completion {
	path, partial, hasValue := strings.Cut(toComplete, "=")
	if !hasValue {
		return setPaths(spec, "", toComplete)
	}
	steps, err := parsePath(strings.TrimPrefix(path, "spec."))
	if err != nil {
		return nil
	}
	leaf := nodeAtPath(spec, steps)
	if leaf == nil {
		return nil
	}
	var out []cobra.Completion
	for _, v := range valueSuggestions(leaf) {
		if strings.HasPrefix(v, partial) {
			out = append(out, cobra.Completion(path+"="+v))
		}
	}

	return out
}

func valueSuggestions(n *node) []string {
	switch {
	case kindOfNode(n) == kindBoolean:
		return []string{"true", "false"}
	case len(n.Enum) > 0:
		values := make([]string, len(n.Enum))
		for i, e := range n.Enum {
			values[i] = formatScalar(decodeJSON(e.Raw))
		}

		return values
	}

	return nil
}

func nodeAtPath(n *node, steps []pathStep) *node {
	for _, step := range steps {
		switch kind := kindOfNode(n); {
		case kind == kindObject && !step.isIndex:
			child, ok := n.Properties[step.key]
			if !ok {
				return nil
			}
			n = &child
		case kind == kindMap && !step.isIndex:
			n = valuesOf(n)
		case kind == kindList && step.isIndex:
			n = itemsOf(n)
		default:
			return nil
		}
	}

	return n
}

func setPaths(n *node, prefix, toComplete string) []cobra.Completion {
	var out []cobra.Completion
	for _, name := range propertyNames(n) {
		child := n.Properties[name]
		out = append(out, pathsOf(&child, prefix+name, toComplete)...)
	}

	return out
}

func pathsOf(n *node, path, toComplete string) []cobra.Completion {
	describe := func(p string) []cobra.Completion {
		if !strings.HasPrefix(p, toComplete) {
			return nil
		}

		return []cobra.Completion{cobra.CompletionWithDesc(p, firstSentence(n.Description))}
	}
	switch kind := kindOfNode(n); {
	case kind == kindObject:
		return setPaths(n, path+".", toComplete)
	case kind == kindMap:
		return describe(path + ".")
	case kind == kindList && kindOfNode(itemsOf(n)) == kindObject:
		return setPaths(itemsOf(n), path+"[0].", toComplete)
	}

	return describe(path + "=")
}
