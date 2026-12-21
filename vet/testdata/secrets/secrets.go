package secrets

import (
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	operator "github.com/capstan-operator/capstan"
)

func Reconcile(r *operator.Request, secret *corev1.Secret) *operator.Result {
	_ = fmt.Errorf("bad password %s", secret.Data["password"])               // want `capstan/secrets: secret.Data\["password"\] of a Secret passed to fmt.Errorf: name the key, never print the value`
	_ = fmt.Errorf("bad password %s", string(secret.Data["password"]))       // want `capstan/secrets: string\(secret.Data\["password"\]\) of a Secret passed to fmt.Errorf`
	_ = errors.New(secret.StringData["token"])                               // want `capstan/secrets: secret.StringData\["token"\] of a Secret passed to errors.New`
	r.Event(operator.Warning, "Rejected", "got %s", secret.Data["password"]) // want `capstan/secrets: secret.Data\["password"\] of a Secret passed to r.Event`
	_ = metav1.Condition{Message: string(secret.Data["password"])}           // want `capstan/secrets: string\(secret.Data\["password"\]\) of a Secret in a condition message`
	var cond metav1.Condition
	cond.Message = string(secret.Data["password"]) // want `capstan/secrets: string\(secret.Data\["password"\]\) of a Secret in a condition message`
	_ = cond

	return operator.Apply()
}

func Names(r *operator.Request, secret *corev1.Secret) error {
	r.Event(operator.Warning, "Missing", "key %q is missing from %s", "password", secret.Name)
	_ = metav1.Condition{Message: "key password is missing"}
	if _, ok := secret.Data["password"]; !ok {
		return fmt.Errorf("secret %s has no key %q", secret.Name, "password")
	}

	return nil
}
