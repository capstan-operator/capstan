package operator

import (
	"fmt"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/internal/diag"
)

type explainKind struct {
	Kind       string
	Group      string
	Plural     string
	Short      []string
	Namespaced bool
}

func (k explainKind) qualified() string {
	if k.Group == "" {
		return k.Plural
	}

	return k.Plural + "." + k.Group
}

func (k explainKind) words() []string {
	words := []string{strings.ToLower(k.Kind), strings.ToLower(k.Plural), strings.ToLower(k.qualified())}
	for _, s := range k.Short {
		words = append(words, strings.ToLower(s))
	}
	if k.Group != "" {
		words = append(words, strings.ToLower(k.Kind+"."+k.Group))
	}

	return words
}

type shortNamer interface{ ShortNames() []string }

func explainKindsOf(opts Options) ([]explainKind, error) {
	var kinds []explainKind
	scheme := opts.Scheme()
	for _, b := range bindingsOf(opts) {
		subject := b.newSubject()
		gvk, err := apiutil.GVKForObject(subject, scheme)
		if err != nil {
			return nil, fmt.Errorf("%T is not in Options.Resources, add operator.KindOf(...) to Resources in bootstrap, or to Requires when another project defines it: %w", subject, err)
		}
		kind := explainKind{Kind: gvk.Kind, Group: gvk.Group, Plural: crd.Resource(gvk.Kind), Namespaced: crd.ScopeOf(subject) != crd.Cluster}
		if s, ok := any(subject).(shortNamer); ok {
			kind.Short = s.ShortNames()
		}
		if !slices.ContainsFunc(kinds, func(k explainKind) bool { return k.Kind == kind.Kind && k.Group == kind.Group }) {
			kinds = append(kinds, kind)
		}
	}
	slices.SortFunc(kinds, func(a, b explainKind) int { return strings.Compare(a.qualified(), b.qualified()) })

	return kinds, nil
}

type kinded interface{ base() explainKind }

func (k explainKind) base() explainKind { return k }

type errUnknownKind struct{ *diag.Diagnostic }

func (e errUnknownKind) Unwrap() error { return e.Diagnostic }

func resolveKind[K kinded](kinds []K, word, command string) (K, error) {
	word = strings.ToLower(word)
	var found []K
	for _, k := range kinds {
		if slices.Contains(k.base().words(), word) {
			found = append(found, k)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		var none K

		return none, unknownKind(word, kinds, command)
	}
	names := make([]string, len(found))
	for i, k := range found {
		names[i] = k.base().qualified()
	}
	var none K

	return none, &diag.Diagnostic{
		Message: fmt.Sprintf("kind %q is ambiguous", word),
		Notes:   []string{"the word matches " + strings.Join(names, ", ")},
		Helps:   []string{"run `capstan " + command + " " + names[0] + "` to pick that one"},
	}
}

func describeKinds[K kinded](kinds []K) string {
	if len(kinds) == 0 {
		return "no kind"
	}
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = k.base().Kind
		if short := k.base().Short; len(short) > 0 {
			names[i] += " (" + strings.Join(short, ", ") + ")"
		}
	}

	return strings.Join(names, ", ")
}

func unknownKind[K kinded](word string, kinds []K, command string) errUnknownKind {
	d := &diag.Diagnostic{
		Message: fmt.Sprintf("unknown kind %q", word),
		Notes:   []string{"the operator reconciles " + describeKinds(kinds)},
	}
	if len(kinds) > 0 {
		d.Helps = []string{"run `capstan " + command + " " + kinds[0].base().Kind + "` with one of these kinds"}
	}

	return errUnknownKind{d}
}
