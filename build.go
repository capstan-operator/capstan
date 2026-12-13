package operator

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/manifest"
)

const buildUsage = "build [--out=deploy] [--check] [--service=NAME] [--namespace=NS] [--watch-namespace=NS]"

type build struct{ opts Options }

func (build) Name() string { return "build" }

func (build) Description() string {
	return "Write the CRDs, RBAC and settings of the operator, and check the API for breaking changes"
}

type buildFlags struct {
	out   string
	check bool
	deployment
}

func (b build) Run(_ context.Context, c *console.Console) error {
	flags := buildFlags{out: "deploy"}
	err := parseFlags("build", buildUsage, c.Args, func(set *flag.FlagSet) {
		set.StringVar(&flags.out, "out", flags.out, "folder to write the files to")
		set.BoolVar(&flags.check, "check", false, "write nothing, fail when the folder differs from what the code gives")
		set.StringVar(&flags.service, "service", "", "Service the webhooks call, default the operator name")
		set.StringVar(&flags.namespace, "namespace", "", "namespace of the operator, default the operator name")
		set.StringVar(&flags.watchNamespace, "watch-namespace", "", "the only namespace the operator watches")
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.out) == "" {
		return errors.New("--out is empty")
	}

	spec, err := manifestSpec(b.opts, flags.deployment)
	if err != nil {
		return err
	}
	files, err := spec.Files()
	if err != nil {
		return err
	}
	schemas, err := schemaFiles(spec.CRDs)
	if err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	problems, err := breakingChanges(root, spec.CRDs)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("breaking changes against the released schema, nothing was written:\n%s", strings.Join(problems, "\n"))
	}

	if grantsAllKinds(b.opts) {
		c.Warn("a controller calls ReadsAllKinds: the operator gets get, list and watch on every resource in every group, cluster-wide")
	}

	if flags.check {
		return checkFiles(flags.out, files)
	}

	return writeFiles(c, flags.out, files, schemas)
}

func checkFiles(out string, want map[string][]byte) error {
	have, err := readFiles(out)
	if err != nil {
		return err
	}
	if diff := manifest.Differences(want, have); len(diff) > 0 {
		return fmt.Errorf("%s is out of date, run build:\n%s", out, strings.Join(diff, "\n"))
	}

	return nil
}

func readFiles(out string) (map[string][]byte, error) {
	have := map[string][]byte{}
	for _, dir := range manifest.Dirs {
		err := filepath.WalkDir(filepath.Join(out, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(out, path)
			if err != nil {
				return err
			}
			have[filepath.ToSlash(rel)] = data

			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}

	return have, nil
}

func writeFiles(c *console.Console, out string, files, schemas map[string][]byte) error {
	for _, dir := range manifest.Dirs {
		if err := os.RemoveAll(filepath.Join(out, dir)); err != nil {
			return err
		}
	}
	if err := write(out, files); err != nil {
		return err
	}
	if err := write(".", schemas); err != nil {
		return err
	}

	for _, name := range slices.Sorted(maps.Keys(files)) {
		c.Successf("wrote %s", filepath.Join(out, name))
	}
	for _, name := range slices.Sorted(maps.Keys(schemas)) {
		c.Successf("wrote %s", name)
	}

	return nil
}

func write(root string, files map[string][]byte) error {
	for name, data := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}

	return nil
}

func grantsAllKinds(opts Options) bool {
	router := routerOf(opts)

	return slices.ContainsFunc(*router.bindings, func(b *Binding) bool { return b.allKinds }) ||
		slices.ContainsFunc(*router.webhooks, func(w *Webhook) bool { return w.allKinds })
}
