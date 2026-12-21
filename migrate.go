package operator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/internal/diag"
)

const migratePageSize = 500

type migrateStorage struct{ opts Options }

func (migrateStorage) Name() string { return "migrate" }

func (migrateStorage) Description() string { return "Rewrite stored objects in the stored version" }

func (m migrateStorage) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

func (m migrateStorage) command(ctx context.Context, c *console.Console) *cobra.Command {
	cmd := withoutFlags(ctx, c, m, m.execute)
	cmd.Long = "Rewrite every stored object in the stored version of its CRD, then drop the old versions from the CRD status."
	cmd.Example = "  capstan migrate"

	return cmd
}

func (m migrateStorage) execute(ctx context.Context, c *console.Console) error {
	api := ClientFrom(ctx)
	if api == nil {
		cfg, err := clusterConfig()
		if err != nil {
			return err
		}
		if api, err = client.New(cfg, client.Options{Scheme: m.opts.Scheme()}); err != nil {
			return err
		}
	}
	defs, err := CustomResourceDefinitions(m.opts, crd.ConversionService{})
	if err != nil {
		return err
	}

	for _, def := range defs {
		if len(def.Spec.Versions) < 2 {
			continue
		}
		done, migrated, err := migrateKind(ctx, api, def)
		if err != nil {
			return fmt.Errorf("%s: %w", def.Name, err)
		}
		if !migrated {
			c.Infof("%s is already stored in %s only", def.Name, crd.StoredVersion(def))
			continue
		}
		c.Successf("%s: rewrote %d objects in %s, stored versions now [%s]", def.Name, done, crd.StoredVersion(def), crd.StoredVersion(def))
	}

	return nil
}

func migrateKind(ctx context.Context, api client.Client, def *apiextensionsv1.CustomResourceDefinition) (int, bool, error) {
	stored := crd.StoredVersion(def)
	live := &unstructured.Unstructured{}
	live.SetGroupVersionKind(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"})
	if err := api.Get(ctx, client.ObjectKey{Name: def.Name}, live); err != nil {
		if apierrors.IsNotFound(err) {
			return 0, false, crdNotInstalled(def.Name, err)
		}

		return 0, false, clusterFailure(fmt.Errorf("read the CRD %s from the cluster: %w", def.Name, err))
	}
	versions, _, err := unstructured.NestedStringSlice(live.Object, "status", "storedVersions")
	if err != nil {
		return 0, false, err
	}
	if slices.Equal(versions, []string{stored}) {
		return 0, false, nil
	}
	if !storesVersion(live, stored) {
		return 0, false, notStoredYet(def.Name, stored)
	}

	count, err := rewriteAll(ctx, api, def.Name, schema.GroupVersionKind{Group: def.Spec.Group, Version: stored, Kind: def.Spec.Names.Kind})
	if err != nil {
		return 0, false, err
	}
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := api.Get(ctx, client.ObjectKey{Name: def.Name}, live); err != nil {
			return err
		}
		if err := unstructured.SetNestedStringSlice(live.Object, []string{stored}, "status", "storedVersions"); err != nil {
			return err
		}

		return api.Status().Update(ctx, live)
	})
	if err != nil {
		return 0, false, fmt.Errorf("update the stored versions: %w", err)
	}

	return count, true, nil
}

func storesVersion(live *unstructured.Unstructured, version string) bool {
	versions, _, _ := unstructured.NestedSlice(live.Object, "spec", "versions")
	for _, v := range versions {
		entry, _ := v.(map[string]any)
		name, _ := entry["name"].(string)
		storage, _ := entry["storage"].(bool)
		if name == version && storage {
			return true
		}
	}

	return false
}

func rewriteAll(ctx context.Context, api client.Client, crdName string, gvk schema.GroupVersionKind) (int, error) {
	count := 0
	var next string
	for {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := api.List(ctx, list, client.Limit(migratePageSize), client.Continue(next)); err != nil {
			return count, conversionFailure(crdName, gvk.Kind+" objects", err, err)
		}
		for i := range list.Items {
			err := api.Patch(ctx, &list.Items[i], client.RawPatch(types.MergePatchType, []byte("{}")))
			if err != nil && !apierrors.IsNotFound(err) {
				item := &list.Items[i]
				location := gvk.Kind + " " + item.GetNamespace() + "/" + item.GetName()

				return count, conversionFailure(crdName, location, err, fmt.Errorf("rewrite %s: %w", location, err))
			}
			count++
		}
		if next = list.GetContinue(); next == "" {
			return count, nil
		}
	}
}

const deploymentDocs = "https://capstan-operator.github.io/docs/0.x/deployment/"

func crdNotInstalled(name string, cause error) *diag.Diagnostic {
	return &diag.Diagnostic{
		Message: "the CRD " + name + " is not installed",
		Cause:   cause,
		Notes:   []string{"migrate rewrites the objects of a CRD that is in the cluster"},
		Helps:   []string{"run `capstan install` to apply the CRDs, then run the command again"},
	}
}

func notStoredYet(name, version string) *diag.Diagnostic {
	return &diag.Diagnostic{
		Message: "the CRD " + name + " in the cluster does not store " + version,
		Notes:   []string{"migrate rewrites objects so they are saved in " + version + ", and the cluster CRD must already store that version"},
		Helps:   []string{"run `capstan install` to apply the new CRDs, then run the command again"},
	}
}

func conversionFailure(crdName, location string, err, otherwise error) error {
	if !conversionWebhookDown(err) {
		return clusterFailure(otherwise)
	}

	text := err.Error()

	return &diag.Diagnostic{
		Message:  "cannot rewrite " + crdName + ", the conversion webhook is not running",
		Location: location,
		Cause:    errors.New(text[strings.Index(text, "conversion webhook"):]),
		Notes:    []string{"with two versions, the API server calls the operator to convert\neach object, so the operator must run before a migrate"},
		Helps: []string{
			"run `capstan dev` in another terminal, then `capstan migrate` again",
			"or deploy the operator first, see " + deploymentDocs,
		},
	}
}

func conversionWebhookDown(err error) bool {
	text := err.Error()
	if !strings.Contains(text, "conversion webhook") {
		return false
	}

	return slices.ContainsFunc([]string{"not found", "connection refused", "no endpoints available"}, func(s string) bool { return strings.Contains(text, s) })
}
