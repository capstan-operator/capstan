package operator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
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
				Name: "member-eu",
				Data: map[string][]byte{memberKubeconfigKey: memberKubeconfig(strings.ReplaceAll(tc.cluster, "FILE", file), strings.ReplaceAll(tc.user, "FILE", file))},
			}

			m, _ := registry.connect("eu", secret)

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
	raw, err := clientcmd.Load(memberKubeconfig("    insecure-skip-tls-verify: true", "    token: t"))
	if err != nil {
		t.Fatal(err)
	}

	if err := rejectUnsafeMemberConfig(raw, true); err != nil {
		t.Fatalf("opted in: %v", err)
	}
	if err := rejectUnsafeMemberConfig(raw, false); err == nil {
		t.Fatal("not opted in: accepted")
	}
}

func TestAMemberKubeconfigWithInlineTokenAndCertificateDataIsAccepted(t *testing.T) {
	raw, err := clientcmd.Load(memberKubeconfig("    certificate-authority-data: Y2E=", "    token: t"))
	if err != nil {
		t.Fatal(err)
	}

	if err := rejectUnsafeMemberConfig(raw, false); err != nil {
		t.Fatal(err)
	}
}

func TestAMemberKubeconfigWithAMissingFilePathIsRejectedByTheSafetyCheckNotTheFileRead(t *testing.T) {
	cases := map[string]struct{ cluster, user, field string }{
		"token file":            {"    insecure-skip-tls-verify: false", "    tokenFile: /nonexistent/f", "tokenFile"},
		"certificate authority": {"    certificate-authority: /nonexistent/f", "    token: t", "certificate-authority"},
		"client certificate":    {"    insecure-skip-tls-verify: false", "    client-certificate: /nonexistent/f\n    client-key-data: aGk=", "client-certificate"},
		"client key":            {"    insecure-skip-tls-verify: false", "    client-key: /nonexistent/f\n    client-certificate-data: aGk=", "client-key"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			secret := &corev1.Secret{Name: "member-eu", Data: map[string][]byte{memberKubeconfigKey: memberKubeconfig(tc.cluster, tc.user)}}

			m, _ := newMemberRegistry(nil, nil, "ns", "acme").connect("eu", secret)

			if m.err == nil || !strings.Contains(m.err.Error(), tc.field+" is not allowed") {
				t.Fatalf("err = %v", m.err)
			}
		})
	}
}
