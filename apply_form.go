package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/ui"
)

type form struct {
	c     *console.Console
	all   bool
	given map[string]bool
}

type fieldAt struct {
	name     string
	path     []pathStep
	node     *node
	required bool
}

func (f fieldAt) title() string {
	parts := make([]string, 0, len(f.path))
	for _, s := range f.path {
		if s.isIndex && len(parts) > 0 {
			parts[len(parts)-1] += s.String()
			continue
		}
		parts = append(parts, s.String())
	}

	return strings.Join(parts, " › ")
}

func (f fieldAt) child(name string, n *node, required bool) fieldAt {
	return fieldAt{name: name, path: append(slices.Clone(f.path), pathStep{key: name}), node: n, required: required}
}

func (f fieldAt) item(i int) fieldAt {
	return fieldAt{name: f.name, path: append(slices.Clone(f.path), pathStep{index: i, isIndex: true}), node: itemsOf(f.node), required: true}
}

func (f *form) givenUnder(path string) bool {
	for given := range f.given {
		if given == path || strings.HasPrefix(given, path+".") {
			return true
		}
	}

	return false
}

func (f *form) fill(ctx context.Context, spec *node, current map[string]any) (map[string]any, error) {
	root := fieldAt{node: spec, required: true}
	normalized, _ := normalizeNumbers(spec, runtime.DeepCopyJSON(current)).(map[string]any)

	return f.section(ctx, root, normalized)
}

func (f *form) section(ctx context.Context, at fieldAt, current map[string]any) (map[string]any, error) {
	out := runtime.DeepCopyJSON(current)
	if out == nil {
		out = map[string]any{}
	}
	var asked, optional []string
	for _, name := range propertyNames(at.node) {
		child := at.node.Properties[name]
		if !askable(&child) || f.given[joinPath(append(slices.Clone(at.path), pathStep{key: name}))] {
			continue
		}
		_, present := out[name]
		if !hasDefault(&child) || present && !f.all {
			asked = append(asked, name)
		} else {
			optional = append(optional, name)
		}
	}
	for _, name := range asked {
		if err := f.ask(ctx, at, name, out); err != nil {
			return nil, err
		}
	}
	more, err := f.pickOptional(ctx, at, optional, out)
	if err != nil {
		return nil, err
	}
	for _, name := range more {
		if err := f.ask(ctx, at, name, out); err != nil {
			return nil, err
		}
	}

	return out, f.recheck(ctx, at, slices.Concat(asked, more), out)
}

func (f *form) pickOptional(ctx context.Context, at fieldAt, optional []string, out map[string]any) ([]string, error) {
	if len(optional) == 0 {
		return nil, nil
	}
	if f.all {
		return optional, nil
	}
	choices := make([]ui.Choice, len(optional))
	var selected []int
	for i, name := range optional {
		child := at.node.Properties[name]
		choices[i] = ui.Choice{Label: name, Hint: defaultHint(&child)}
		if _, present := out[name]; present {
			selected = append(selected, i)
		}
	}
	title := "Edit optional fields?"
	if len(at.path) > 0 {
		title = "Edit optional fields of " + at.title() + "?"
	}
	picked, err := ui.MultiSelect(ctx, f.c, title, choices, selected)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(picked))
	for i, p := range picked {
		names[i] = optional[p]
	}

	return names, nil
}

func defaultHint(n *node) string {
	if n.Default == nil {
		return ""
	}
	text := string(n.Default.Raw)
	if runes := []rune(text); len(runes) > 24 {
		text = string(runes[:23]) + "…"
	}

	return "default " + text
}

func askable(n *node) bool {
	switch kind := kindOfNode(n); kind {
	case kindRaw:
		return false
	case kindMap:
		return kindOfNode(valuesOf(n)).scalar()
	case kindList:
		return kindOfNode(itemsOf(n)) != kindRaw
	}

	return true
}

func (f *form) ask(ctx context.Context, at fieldAt, name string, out map[string]any) error {
	child := at.node.Properties[name]
	target := at.child(name, &child, isRequired(at.node, name))
	value, keep, err := f.value(ctx, target, out[name])
	if err != nil {
		return err
	}
	if keep {
		out[name] = value
	} else {
		delete(out, name)
	}

	return nil
}

func (f *form) value(ctx context.Context, at fieldAt, current any) (any, bool, error) {
	switch kind := kindOfNode(at.node); kind {
	case kindObject:
		return f.object(ctx, at, current)
	case kindList:
		return f.list(ctx, at, current)
	case kindMap:
		return f.mapOf(ctx, at, current)
	default:
		return f.scalar(ctx, at, kind, current)
	}
}

func (f *form) object(ctx context.Context, at fieldAt, current any) (any, bool, error) {
	existing, present := current.(map[string]any)
	if !at.required && !hasDefault(at.node) && !present {
		configure, err := ui.Confirm(ctx, f.c, "Configure "+at.name+"?", false)
		if err != nil || !configure {
			return nil, false, err
		}
	}
	ui.Section(f.c, at.title())
	out, err := f.section(ctx, at, existing)

	return out, err == nil, err
}

const maxRechecks = 20

func (f *form) recheck(ctx context.Context, at fieldAt, asked []string, out map[string]any) error {
	if len(at.node.XValidations) == 0 {
		return nil
	}
	for range maxRechecks {
		errs, err := celErrors(ctx, at.node, field.NewPath(at.title()), out)
		if err != nil || len(errs) == 0 {
			return err
		}
		names := f.explain(at, errs, asked)
		if len(names) == 0 {
			return fmt.Errorf("%s: %s, and no field of it can be asked again", at.title(), errs[0].Detail)
		}
		for _, name := range names {
			if err := f.ask(ctx, at, name, out); err != nil {
				return err
			}
		}
	}

	return fmt.Errorf("%s: rules still fail after %d attempts", at.title(), maxRechecks)
}

func (f *form) explain(at fieldAt, errs field.ErrorList, asked []string) []string {
	var names []string
	for _, failure := range errs {
		ui.Warnf(f.c, "%s", failure.Detail)
		for _, name := range referencedFields(at.node, failure) {
			if askable(new(at.node.Properties[name])) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		names = asked
	}
	names = slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return f.givenUnder(joinPath(append(slices.Clone(at.path), pathStep{key: name})))
	})
	slices.Sort(names)

	return names
}

func (f *form) list(ctx context.Context, at fieldAt, current any) (any, bool, error) {
	items := itemsOf(at.node)
	existing, _ := current.([]any)
	if f.given[joinPath(at.path)] {
		return existing, true, nil
	}
	if kindOfNode(items).scalar() {
		return f.scalarList(ctx, at, existing)
	}

	return f.objectList(ctx, at, existing)
}

func (f *form) scalarList(ctx context.Context, at fieldAt, existing []any) (any, bool, error) {
	if len(existing) > 0 {
		keep, err := ui.Confirm(ctx, f.c, fmt.Sprintf("Keep %s as %s?", at.title(), joinValues(existing)), true)
		if err != nil || keep {
			return existing, err == nil, err
		}
	}
	items := itemsOf(at.node)
	list := []any{}
	for at.node.MaxItems == nil || int64(len(list)) < *at.node.MaxItems {
		required := at.node.MinItems != nil && int64(len(list)) < *at.node.MinItems
		text, err := ui.Ask(ctx, f.c, ui.Question{
			Title:       at.title() + "[" + strconv.Itoa(len(list)) + "]",
			Placeholder: "empty line ends" + limitsOf(at.node),
			Check:       textCheck(items, required),
		})
		if err != nil {
			return nil, false, err
		}
		if text == "" {
			break
		}
		value, err := parseValue(items, text, at.title())
		if err != nil {
			return nil, false, err
		}
		list = append(list, value)
	}

	return list, len(list) > 0 || at.required, nil
}

func joinValues(values []any) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = formatScalar(v)
	}

	return strings.Join(parts, ", ")
}

func (f *form) objectList(ctx context.Context, at fieldAt, existing []any) (any, bool, error) {
	list := make([]any, 0, len(existing))
	noun := singular(at.name)
	for i := 0; ; i++ {
		if at.node.MaxItems != nil && int64(i) >= *at.node.MaxItems {
			break
		}
		var seed map[string]any
		if i < len(existing) {
			seed, _ = existing[i].(map[string]any)
		} else {
			again, err := f.wantsAnother(ctx, at, noun, i)
			if err != nil {
				return nil, false, err
			}
			if !again {
				break
			}
		}
		ui.Section(f.c, at.item(i).title())
		item, err := f.section(ctx, at.item(i), seed)
		if err != nil {
			return nil, false, err
		}
		list = append(list, item)
	}

	return list, len(list) > 0 || at.required, nil
}

func (f *form) wantsAnother(ctx context.Context, at fieldAt, noun string, count int) (bool, error) {
	if at.node.MinItems != nil && int64(count) < *at.node.MinItems {
		return true, nil
	}
	question := "Add a " + noun + "?"
	if count > 0 {
		question = "Add another " + noun + "?"
	}
	again, err := ui.Confirm(ctx, f.c, question, false)

	if errors.Is(err, ui.ErrCancelled) {
		return false, err
	}

	return err == nil && again, nil
}

func singular(name string) string {
	switch {
	case strings.HasSuffix(name, "ies"):
		return strings.TrimSuffix(name, "ies") + "y"
	case strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss"):
		return strings.TrimSuffix(name, "s")
	}

	return name
}

func (f *form) mapOf(ctx context.Context, at fieldAt, current any) (any, bool, error) {
	existing, _ := current.(map[string]any)
	if f.givenUnder(joinPath(at.path)) {
		return existing, true, nil
	}
	if len(existing) > 0 {
		keep, err := ui.Confirm(ctx, f.c, fmt.Sprintf("Keep %s as %s?", at.title(), joinPairs(existing)), true)
		if err != nil || keep {
			return existing, err == nil, err
		}
	}
	values := valuesOf(at.node)
	out := map[string]any{}
	for {
		text, err := ui.Ask(ctx, f.c, ui.Question{
			Title:       at.title(),
			Placeholder: "key=value, empty line ends",
			Check:       pairCheck(values),
		})
		if err != nil {
			return nil, false, err
		}
		if text == "" {
			break
		}
		key, raw, _ := strings.Cut(text, "=")
		if out[key], err = parseValue(values, raw, at.title()); err != nil {
			return nil, false, err
		}
	}

	return out, len(out) > 0 || at.required, nil
}

func joinPairs(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, k := range keys {
		keys[i] = k + "=" + formatScalar(m[k])
	}

	return strings.Join(keys, ", ")
}

func pairCheck(values *node) func(string) error {
	return func(text string) error {
		if text == "" {
			return nil
		}
		key, raw, ok := strings.Cut(text, "=")
		if !ok || key == "" {
			return errors.New("write key=value")
		}

		return textCheck(values, true)(raw)
	}
}

func (f *form) scalar(ctx context.Context, at fieldAt, kind nodeKind, current any) (any, bool, error) {
	if f.given[joinPath(at.path)] {
		return current, current != nil, nil
	}
	fallback, hasFallback := fallbackOf(at.node, current)
	var text string
	var err error
	switch {
	case kind == kindBoolean:
		text, err = f.yesNo(ctx, at, fallback)
	case len(at.node.Enum) > 0:
		text, err = f.choose(ctx, at, fallback, hasFallback)
	default:
		text, err = ui.Ask(ctx, f.c, ui.Question{
			Title:       at.title(),
			Placeholder: placeholderOf(at.node, fallback),
			Fallback:    fallback,
			Check:       textCheck(at.node, at.required && !hasFallback),
		})
	}
	if err != nil {
		return nil, false, err
	}
	if text == "" || current == nil && hasFallback && text == fallback || current == nil && !at.required && kind == kindBoolean && text == "false" {
		return nil, false, nil
	}
	value, err := parseValue(at.node, text, at.title())

	return value, err == nil, err
}

func (f *form) yesNo(ctx context.Context, at fieldAt, fallback string) (string, error) {
	yes, err := ui.Confirm(ctx, f.c, at.title()+"?", fallback == "true")

	return strconv.FormatBool(yes), err
}

func (f *form) choose(ctx context.Context, at fieldAt, fallback string, hasFallback bool) (string, error) {
	values := make([]string, len(at.node.Enum))
	choices := make([]ui.Choice, 0, len(values)+1)
	skippable := !at.required && !hasFallback
	if skippable {
		choices = append(choices, ui.Choice{Label: "none", Hint: "leave it out"})
	}
	chosen := 0
	for i, e := range at.node.Enum {
		values[i] = formatScalar(decodeJSON(e.Raw))
		choices = append(choices, ui.Choice{Label: values[i]})
		if values[i] == fallback {
			chosen = len(choices) - 1
		}
	}
	picked, err := ui.Select(ctx, f.c, at.title(), choices, chosen)
	if err != nil {
		return "", err
	}
	if skippable {
		if picked == 0 {
			return "", nil
		}
		picked--
	}

	return values[picked], nil
}

func decodeJSON(raw []byte) any {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}

	return v
}

func fallbackOf(n *node, current any) (string, bool) {
	if current != nil {
		return formatScalar(current), true
	}
	if n.Default != nil {
		return formatScalar(decodeJSON(n.Default.Raw)), true
	}

	return "", false
}

func formatScalar(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}

		return strconv.FormatFloat(v, 'f', -1, 64)
	}

	return fmt.Sprint(v)
}

func placeholderOf(n *node, fallback string) string {
	limits := limitsOf(n)
	switch {
	case fallback != "" && limits != "":
		return fallback + limits
	case fallback != "":
		return fallback
	}

	return strings.TrimSpace(limits)
}

func limitsOf(n *node) string {
	var parts []string
	if n.Minimum != nil {
		parts = append(parts, "min "+formatScalar(*n.Minimum))
	}
	if n.Maximum != nil {
		parts = append(parts, "max "+formatScalar(*n.Maximum))
	}
	if n.MinItems != nil {
		parts = append(parts, "at least "+strconv.FormatInt(*n.MinItems, 10)+" items")
	}
	if n.MaxItems != nil {
		parts = append(parts, "at most "+strconv.FormatInt(*n.MaxItems, 10)+" items")
	}
	if n.MinLength != nil {
		parts = append(parts, "min length "+strconv.FormatInt(*n.MinLength, 10))
	}
	if n.MaxLength != nil {
		parts = append(parts, "max length "+strconv.FormatInt(*n.MaxLength, 10))
	}
	if n.Pattern != "" && !n.XIntOrString {
		parts = append(parts, "pattern "+n.Pattern)
	}
	if len(parts) == 0 {
		return ""
	}

	return "  (" + strings.Join(parts, ", ") + ")"
}

func textCheck(n *node, required bool) func(string) error {
	var pattern *regexp.Regexp
	if n.Pattern != "" && !n.XIntOrString {
		pattern, _ = regexp.Compile(n.Pattern)
	}

	return func(text string) error {
		if text == "" {
			if required {
				return errors.New("a value is required")
			}

			return nil
		}
		if pattern != nil && !pattern.MatchString(text) {
			return fmt.Errorf("%q does not match %s", text, n.Pattern)
		}
		if err := lengthCheck(n, text); err != nil {
			return err
		}
		value, err := parseValue(n, text, "value")
		if err != nil {
			return errors.New(strings.TrimPrefix(err.Error(), "value: "))
		}

		return rangeCheck(n, value)
	}
}

func lengthCheck(n *node, text string) error {
	length := int64(len([]rune(text)))
	if n.MinLength != nil && length < *n.MinLength {
		return fmt.Errorf("at least %d characters", *n.MinLength)
	}
	if n.MaxLength != nil && length > *n.MaxLength {
		return fmt.Errorf("at most %d characters", *n.MaxLength)
	}

	return nil
}

func rangeCheck(n *node, value any) error {
	var number float64
	switch v := value.(type) {
	case int64:
		number = float64(v)
	case float64:
		number = v
	default:
		return nil
	}
	if n.Minimum != nil && number < *n.Minimum {
		return fmt.Errorf("at least %s", formatScalar(*n.Minimum))
	}
	if n.Maximum != nil && number > *n.Maximum {
		return fmt.Errorf("at most %s", formatScalar(*n.Maximum))
	}

	return nil
}
