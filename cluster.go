package operator

import (
	"errors"
	"net"
	"net/url"
	"strings"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/capstan-operator/capstan/internal/diag"
)

func clusterConfig() (*rest.Config, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, diag.NoCluster(err, false)
	}

	return cfg, nil
}

func unreachable(err error) bool {
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return strings.Contains(err.Error(), "dial") || strings.Contains(err.Error(), "no such host")
	}

	return false
}

func clusterFailure(err error) error {
	if unreachable(err) {
		return diag.NoCluster(err, false)
	}

	return err
}
