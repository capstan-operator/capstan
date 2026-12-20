package operator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func memberKubeconfig(cluster, user string) []byte {
	return []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: https://127.0.0.1:1
%s
users:
- name: u
  user:
%s
contexts:
- name: x
  context: {cluster: c, user: u}
current-context: x
`, cluster, user))
}

func TestAMemberKubeconfigWithAFileOrPluginCredentialIsRejectedAndNamesTheField(t *testing.T) {
	cases := map[string]struct{ cluster, user, field string }{
		"exec":                  {"    insecure-skip-tls-verify: false", "    exec: {apiVersion: client.authentication.k8s.io/v1, command: /bin/true}", "exec"},
		"auth provider":         {"    insecure-skip-tls-verify: false", "    auth-provider: {name: gcp}", "auth-provider"},
		"token file":            {"    insecure-skip-tls-verify: false", "    tokenFile: FILE", "tokenFile"},
		"certificate authority": {"    certificate-authority: FILE", "    token: t", "certificate-authority"},
		"client certificate":    {"    insecure-skip-tls-verify: false", "    client-certificate: FILE\n    client-key-data: aGk=", "client-certificate"},
		"client key":            {"    insecure-skip-tls-verify: false", "    client-key: FILE\n    client-certificate-data: aGk=", "client-key"},
		"insecure":              {"    insecure-skip-tls-verify: true", "    token: t", "insecure-skip-tls-verify"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "f")
			if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			registry := newMemberRegistry(nil, nil, "ns", "acme")
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "member-eu"},
				Data:       map[string][]byte{memberKubeconfigKey: memberKubeconfig(strings.ReplaceAll(tc.cluster, "FILE", file), strings.ReplaceAll(tc.user, "FILE", file))},
			}

			m := registry.connect("eu", secret)

			if m.err == nil || !strings.Contains(m.err.Error(), tc.field+" ") || !strings.Contains(m.err.Error(), "Secret member-eu") {
				t.Fatalf("err = %v", m.err)
			}
			if m.cluster != nil {
				t.Fatal("the member connected")
			}
		})
	}
}

func TestInsecureMemberKubeconfigIsAcceptedOnlyWhenTheAuthorOptsIn(t *testing.T) {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(memberKubeconfig("    insecure-skip-tls-verify: true", "    token: t"))
	if err != nil {
		t.Fatal(err)
	}

	if err := rejectUnsafeMemberConfig(cfg, true); err != nil {
		t.Fatalf("opted in: %v", err)
	}
	if err := rejectUnsafeMemberConfig(cfg, false); err == nil {
		t.Fatal("not opted in: accepted")
	}
}

func TestAMemberKubeconfigWithInlineTokenAndCertificateDataIsAccepted(t *testing.T) {
	cfg := &rest.Config{BearerToken: "t", TLSClientConfig: rest.TLSClientConfig{CAData: []byte("ca")}}

	if err := rejectUnsafeMemberConfig(cfg, false); err != nil {
		t.Fatal(err)
	}
}
