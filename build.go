package operator

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/manifest"
)

type build struct{ opts Options }

func (build) Name() string { return "build" }

func (build) Description() string { return "Write the CRDs, RBAC and Deployment" }

type buildFlags struct {
	out   string
	check bool
	deployment
}

func (b build) Run(ctx context.Context, c *console.Console) error { return runBuiltin(ctx, c, b) }

func (b build) command(ctx context.Context, c *console.Console) *cobra.Command {
	flags := buildFlags{out: "deploy"}
	cmd := &cobra.Command{
		Use:   "build",
		Short: b.Description(),
		Long: `Write the CRDs, RBAC, settings and Deployment of the operator to a folder.
Check the API for breaking changes against the files already there.`,
		Example: `  capstan build
  capstan build --out=manifests --image=registry.example.com/team-operator:v1
  capstan build --check`,
		Args: noArgs,
		RunE: func(*cobra.Command, []string) error {
			return b.execute(ctx, c, flags)
		},
	}
	set := cmd.Flags()
	set.StringVar(&flags.out, "out", flags.out, "folder to write the files to")
	set.BoolVar(&flags.check, "check", false, "write nothing, fail when the folder differs from what the code gives")
	set.StringVar(&flags.service, "service", "", "Service the webhooks call, defaults to the operator name")
	set.StringVar(&flags.namespace, "namespace", "", "namespace of the operator, defaults to the operator name")
	set.StringVar(&flags.watchNamespace, "watch-namespace", "", "the only namespace the operator watches, defaults to all")
	set.StringVar(&flags.image, "image", "", "image of the operator Deployment, defaults to <name>:dev")

	return cmd
}

func (b build) execute(_ context.Context, c *console.Console, flags buildFlags) error {
	if strings.TrimSpace(flags.out) == "" {
		return &diag.Diagnostic{Message: "--out is empty", Helps: []string{"pass the folder to write to, such as --out=deploy"}}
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
		return breakingChangesError(root, problems)
	}

	if grantsAllKinds(b.opts) {
		c.Warn("a controller calls ReadsAllKinds: the operator gets get, list and watch on every resource in every group, cluster-wide")
	}

	if flags.check {
		if err := checkFiles(flags.out, files); err != nil {
			return err
		}
		if err := checkSchemas(root, schemas); err != nil {
			return err
		}
		c.Successf("%s is up to date", flags.out)

		return nil
	}

	return writeFiles(c, flags.out, files, schemas)
}

func checkFiles(out string, want map[string][]byte) error {
	have, err := readFiles(out)
	if err != nil {
		return err
	}
	if diff := manifest.Differences(want, have); len(diff) > 0 {
		return &diag.Diagnostic{
			Message: out + " is out of date",
			Notes:   []string{strings.Join(diff, "\n")},
			Helps:   []string{"run `capstan build` to write the files again, then commit them"},
		}
	}

	return nil
}

func checkSchemas(root string, want map[string][]byte) error {
	paths, err := filepath.Glob(filepath.Join(root, schemaPath("*")))
	if err != nil {
		return err
	}
	have := map[string][]byte{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		have[filepath.ToSlash(rel)] = data
	}
	if diff := manifest.Differences(want, have); len(diff) > 0 {
		return &diag.Diagnostic{
			Message: "the api schema snapshots are out of date",
			Notes:   []string{strings.Join(diff, "\n")},
			Helps:   []string{"run `capstan build` to write the files again, then commit them"},
		}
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
	have, err := readFiles(out)
	if err != nil {
		return err
	}
	changed := false
	for _, name := range slices.Sorted(maps.Keys(have)) {
		if _, kept := files[name]; kept {
			continue
		}
		if err := os.Remove(filepath.Join(out, filepath.FromSlash(name))); err != nil {
			return err
		}
		c.Successf("removed %s", filepath.Join(out, name))
		changed = true
	}
	for _, set := range []struct {
		root  string
		files map[string][]byte
	}{{out, files}, {".", schemas}} {
		for _, name := range slices.Sorted(maps.Keys(set.files)) {
			path := filepath.Join(set.root, filepath.FromSlash(name))
			if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, set.files[name]) {
				continue
			}
			verb := "created"
			if _, err := os.Stat(path); err == nil {
				verb = "updated"
			}
			if err := write(set.root, map[string][]byte{name: set.files[name]}); err != nil {
				return err
			}
			c.Successf("%s %s", verb, path)
			changed = true
		}
	}
	if !changed {
		c.Successf("%s is up to date", out)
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
