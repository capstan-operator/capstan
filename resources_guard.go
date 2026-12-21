package operator

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

var resourceBase = reflect.TypeFor[Resource]()

func embedsResource(typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return false
	}
	for field := range typ.Fields() {
		if field.Anonymous && field.Type == resourceBase {
			return true
		}
	}

	return false
}

func usedKinds(router *Router) []client.Object {
	return append(hubKinds(router), memberUsedKinds(router)...)
}

func hubKinds(router *Router) []client.Object {
	var used []client.Object
	for _, b := range *router.bindings {
		subject, owned, reads, patches := b.kinds()
		used = append(used, subject)
		used = append(used, owned...)
		used = append(used, reads...)
		used = append(used, patches...)
	}
	for _, w := range *router.webhooks {
		used = append(used, w.newSubject())
		for _, k := range w.reads {
			used = append(used, k.new())
		}
	}

	return used
}

func memberUsedKinds(router *Router) []client.Object {
	var used []client.Object
	for _, b := range *router.bindings {
		for _, k := range b.memberKinds {
			used = append(used, k.new())
		}
		for _, k := range b.memberReads {
			used = append(used, k.new())
		}
	}

	return used
}

func checkResources(opts Options) error {
	set, err := newKindSet(opts.Resources, opts.Requires, opts.Conversions)
	if err != nil {
		return fmt.Errorf("Options: %w", err)
	}

	var errs []error
	reported := map[reflect.Type]bool{}
	for _, obj := range usedKinds(routerOf(opts)) {
		typ := reflect.TypeOf(obj)
		if reported[typ] || !embedsResource(typ) || set.isRegistered(obj) {
			continue
		}
		reported[typ] = true
		errs = append(errs, unregisteredType(typ))
	}

	errs = append(errs, unlistedConversions(set)...)
	if len(errs) == 0 {
		errs = append(errs, set.verifyConversions())
	}

	return errors.Join(errs...)
}

func unlistedConversions(set *kindSet) []error {
	listed := map[reflect.Type]bool{}
	for _, t := range set.custom {
		listed[reflect.TypeOf(t.Object)] = true
	}

	var errs []error
	for _, l := range set.links {
		for _, typ := range []reflect.Type{l.older, l.newer} {
			if listed[typ] {
				continue
			}
			errs = append(errs, fmt.Errorf("operator.Converts links %s and %s, but %w", l.older.Elem(), l.newer.Elem(), unregisteredType(typ)))
		}
	}

	return errs
}

const addToResources = "to Resources in bootstrap, or to Requires when another project defines it"

func notRegistered(subject any, cause error) error {
	return fmt.Errorf("%T is not in Options.Resources, add operator.KindOf(...) %s: %w", subject, addToResources, cause)
}

func unregisteredType(typ reflect.Type) error {
	return fmt.Errorf("%s is not in Options.Resources: add operator.KindOf(%s.GroupVersion, &%s{}) %s", typ.Elem().Name(), pkgOf(typ), typ.Elem(), addToResources)
}

func pkgOf(typ reflect.Type) string {
	pkg, _, _ := strings.Cut(typ.Elem().String(), ".")

	return pkg
}
