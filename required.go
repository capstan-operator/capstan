package operator

import (
	"errors"
	"fmt"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
)

func checkRequiredServed(cfg *rest.Config, opts Options) error {
	required := opts.RequiredTypes()
	if len(required) == 0 {
		return nil
	}
	client, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return fmt.Errorf("check Options.Requires: %w", err)
	}

	var errs []error
	for _, t := range required {
		kind := reflect.TypeOf(t.Object).Elem().Name()
		served, err := isServed(client, t, kind)
		if err != nil {
			return fmt.Errorf("check Options.Requires: %w", err)
		}
		if !served {
			errs = append(errs, fmt.Errorf("%s %s is not served by the cluster; install it first", t.GroupVersion, kind))
		}
	}

	return errors.Join(errs...)
}

func isServed(client discovery.ServerResourcesInterface, t CustomType, kind string) (bool, error) {
	list, err := client.ServerResourcesForGroupVersion(t.GroupVersion.String())
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, r := range list.APIResources {
		if r.Kind == kind {
			return true, nil
		}
	}

	return false, nil
}
