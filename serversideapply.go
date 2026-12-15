package operator

import "sigs.k8s.io/controller-runtime/pkg/client"

var serverSideApply client.Patch = client.Apply //nolint:staticcheck // unstructured objects are not runtime.ApplyConfiguration
