package operator

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
)

const requiredDiscoveryTimeout = 30 * time.Second

func (o Options) requiredOnHub() []CustomType {
	used := map[reflect.Type]bool{}
	for _, obj := range hubKinds(routerOf(o)) {
		used[reflect.TypeOf(obj)] = true
	}

	return slices.DeleteFunc(o.RequiredTypes(), func(t CustomType) bool { return !used[reflect.TypeOf(t.Object)] })
}

// RequiredInMembers lists the kinds in o.Requires that a controller uses in members.
func (o Options) RequiredInMembers() []CustomType {
	used := map[reflect.Type]bool{}
	for _, obj := range memberUsedKinds(routerOf(o)) {
		used[reflect.TypeOf(obj)] = true
	}

	return slices.DeleteFunc(o.RequiredTypes(), func(t CustomType) bool { return !used[reflect.TypeOf(t.Object)] })
}

func checkRequiredServed(ctx context.Context, cfg *rest.Config, opts Options) error {
	required := opts.requiredOnHub()
	if len(required) == 0 {
		return nil
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, requiredDiscoveryTimeout)
		defer cancel()
	}
	client, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return fmt.Errorf("check Options.Requires: %w", err)
	}

	var errs []error
	for _, t := range required {
		kind := reflect.TypeOf(t.Object).Elem().Name()
		served, err := isServed(ctx, client, t, kind)
		if err != nil {
			return fmt.Errorf("check Options.Requires: %w", err)
		}
		if !served {
			errs = append(errs, fmt.Errorf("%s %s is not served by the cluster; install it first", t.GroupVersion, kind))
		}
	}

	return errors.Join(errs...)
}

func isServed(ctx context.Context, client discovery.DiscoveryInterface, t CustomType, kind string) (bool, error) {
	list, err := discoverGroupVersion(ctx, client, t.GroupVersion.String())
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

func discoverGroupVersion(ctx context.Context, client discovery.DiscoveryInterface, groupVersion string) (*metav1.APIResourceList, error) {
	var list metav1.APIResourceList
	err := client.RESTClient().Get().AbsPath(discoveryPath(groupVersion)).Do(ctx).Into(&list)
	if err != nil {
		return nil, err
	}

	return &list, nil
}

func discoveryPath(groupVersion string) string {
	if !strings.Contains(groupVersion, "/") {
		return "/api/" + groupVersion
	}

	return "/apis/" + groupVersion
}
