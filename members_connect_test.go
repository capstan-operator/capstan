package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type fakeMemberAPI struct {
	server  *httptest.Server
	opened  atomic.Int32
	closed  atomic.Int32
	version atomic.Int32
}

func newFakeMemberAPI(t *testing.T) *fakeMemberAPI {
	t.Helper()
	api := &fakeMemberAPI{}
	api.server = httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(api.server.Close)

	return api
}

func (a *fakeMemberAPI) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/version":
		a.version.Add(1)
		_, _ = fmt.Fprint(w, `{"major":"1","minor":"30"}`)
	case "/api":
		_, _ = fmt.Fprint(w, `{"kind":"APIVersions","versions":["v1"]}`)
	case "/apis":
		_, _ = fmt.Fprint(w, `{"kind":"APIGroupList","apiVersion":"v1","groups":[]}`)
	case "/api/v1":
		_, _ = fmt.Fprint(w, `{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"configmaps","namespaced":true,"kind":"ConfigMap","verbs":["get","list","watch"]}]}`)
	case "/api/v1/configmaps", "/api/v1/namespaces/caches/configmaps":
		if r.URL.Query().Get("watch") == "true" {
			a.opened.Add(1)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			a.closed.Add(1)

			return
		}
		body, _ := json.Marshal(map[string]any{"kind": "ConfigMapList", "apiVersion": "v1", "metadata": map[string]string{"resourceVersion": "1"}, "items": []any{}})
		_, _ = w.Write(body)
	default:
		http.NotFound(w, r)
	}
}

func (a *fakeMemberAPI) kubeconfig() []byte {
	return []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: %s
users:
- name: u
  user:
    token: t
contexts:
- name: x
  context: {cluster: c, user: u}
current-context: x
`, a.server.URL))
}

func connectedRegistry(t *testing.T, timeout time.Duration) *memberRegistry {
	t.Helper()
	registry := newMemberRegistry(nil, scheme.Scheme, "operators", "acme")
	registry.timeout = timeout
	registry.ctx = t.Context()
	registry.insecure = true
	tracker := newReadTracker()
	_, err := registry.subscribe("acme.test", "Cache", []memberKind{{typ: "*v1.ConfigMap", new: func() client.Object { return &corev1.ConfigMap{} }}}, nil, tracker)
	if err != nil {
		t.Fatal(err)
	}

	return registry
}

func TestAMemberWatchOutlivesTheMemberTimeout(t *testing.T) {
	api := newFakeMemberAPI(t)
	registry := connectedRegistry(t, 200*time.Millisecond)
	secret := &corev1.Secret{Name: "member-eu", Data: map[string][]byte{memberKubeconfigKey: api.kubeconfig()}}

	m, _ := registry.connect("eu", secret)

	if m.err != nil {
		t.Fatal(m.err)
	}
	t.Cleanup(m.stop)
	deadline := time.Now().Add(5 * time.Second)
	for api.opened.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(time.Second)
	if api.opened.Load() != 1 || api.closed.Load() != 0 {
		t.Fatalf("watches opened = %d, closed by the client = %d", api.opened.Load(), api.closed.Load())
	}
}

func TestAMemberThatHangsDoesNotBlockTheRegistryWhileItConnects(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held sync.WaitGroup
	held.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	})
	t.Cleanup(func() { _ = listener.Close(); held.Wait() })
	registry := connectedRegistry(t, 2*time.Second)
	kubeconfig := strings.ReplaceAll(string(memberKubeconfig("    insecure-skip-tls-verify: true", "    token: t")), "https://127.0.0.1:1", "https://"+listener.Addr().String())
	secret := &corev1.Secret{Name: "member-eu", Labels: map[string]string{registry.keys.member: "eu"}, ResourceVersion: "1", Data: map[string][]byte{memberKubeconfigKey: []byte(kubeconfig)}}

	registry.upsert(secret)

	done := make(chan struct{})
	go func() { _ = registry.names(); close(done) }()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("the registry is locked while the member connects")
	}
	m, _ := registry.get("eu")
	if err := m.reachable(t.Context()); err == nil {
		t.Fatal("a member that is still connecting answered")
	}
}

func TestAMemberThatFailsToConnectIsTriedAgainWithoutAnEditToItsSecret(t *testing.T) {
	api := newFakeMemberAPI(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	registry := connectedRegistry(t, time.Second)
	kubeconfig := strings.ReplaceAll(string(memberKubeconfig("    insecure-skip-tls-verify: true", "    token: t")), "https://127.0.0.1:1", "http://"+address)
	secret := &corev1.Secret{Name: "member-eu", Labels: map[string]string{registry.keys.member: "eu"}, ResourceVersion: "1", Data: map[string][]byte{memberKubeconfigKey: []byte(kubeconfig)}}
	registry.upsert(secret)
	m, _ := registry.get("eu")
	if err := m.reachable(t.Context()); err == nil {
		t.Fatal("a member that is down answered")
	}

	back, err := net.Listen("tcp", address)
	if err != nil {
		t.Skipf("the port was taken: %v", err)
	}
	proxy := &http.Server{Handler: http.HandlerFunc(api.serve), ReadHeaderTimeout: time.Second}
	go func() { _ = proxy.Serve(back) }()
	t.Cleanup(func() { _ = proxy.Close() })

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if m, ok := registry.get("eu"); ok && m.err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	m, _ = registry.get("eu")
	t.Fatalf("the member never recovered: %v", m.err)
}

func TestARegistryResyncsItsSubscribersWhenAMemberFinishesConnecting(t *testing.T) {
	api := newFakeMemberAPI(t)
	registry := connectedRegistry(t, time.Second)
	secret := &corev1.Secret{Name: "member-eu", Labels: map[string]string{registry.keys.member: "eu"}, ResourceVersion: "1", Data: map[string][]byte{memberKubeconfigKey: api.kubeconfig()}}

	registry.upsert(secret)

	select {
	case <-registry.subs[0].events:
	case <-time.After(5 * time.Second):
		t.Fatal("no resync after the member connected")
	}
	m, _ := registry.get("eu")
	if m.err != nil {
		t.Fatal(m.err)
	}
}

func TestAReadOfAKindTheControllerAlsoOwnsInMembersSeesObjectsTheSubjectDoesNotOwn(t *testing.T) {
	registry := newMemberRegistry(nil, scheme.Scheme, "operators", "acme")
	binding := (&Binding{}).Members().OwnsInMembers[corev1.ConfigMap]().ReadsKindInMembers(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"})
	kinds := make([]memberKind, len(binding.memberKinds))
	for i, k := range binding.memberKinds {
		kinds[i] = memberKind{typ: k.typ.String(), new: k.new}
	}
	if _, err := registry.subscribe("acme.test", "Cache", kinds, binding.memberReadKinds(), newReadTracker()); err != nil {
		t.Fatal(err)
	}

	byObject := registry.byObject()

	if len(byObject) != 0 {
		t.Fatalf("the cache hides the objects of %d kinds that a read needs whole", len(byObject))
	}
}

func labelledSecret(registry *memberRegistry, version string, kubeconfig []byte) *corev1.Secret {
	return &corev1.Secret{Name: "member-eu", Labels: map[string]string{registry.keys.member: "eu"}, ResourceVersion: version, Data: map[string][]byte{memberKubeconfigKey: kubeconfig}}
}

func awaitMember(t *testing.T, registry *memberRegistry, what string, ok func(*member) bool) *member {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m, found := registry.get("eu"); found && ok(m) {
			return m
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the member never %s", what)

	return nil
}

func hangingServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
	})

	return "http://" + listener.Addr().String()
}

func TestAnEditedMemberSecretKeepsTheMemberReachableUntilTheNewConnectionIsReady(t *testing.T) {
	first, second := newFakeMemberAPI(t), newFakeMemberAPI(t)
	registry := connectedRegistry(t, 300*time.Millisecond)
	registry.upsert(labelledSecret(registry, "1", first.kubeconfig()))
	serving := awaitMember(t, registry, "connected", func(m *member) bool { return m.err == nil })
	slow := strings.ReplaceAll(string(first.kubeconfig()), first.server.URL, hangingServer(t))

	registry.upsert(labelledSecret(registry, "2", []byte(slow)))

	time.Sleep(time.Second)
	if m, _ := registry.get("eu"); m != serving || m.reachable(t.Context()) != nil {
		t.Fatal("the member stopped answering while the new connection was being set up")
	}
	registry.upsert(labelledSecret(registry, "3", second.kubeconfig()))
	swapped := awaitMember(t, registry, "swapped", func(m *member) bool { return m != serving })
	if err := swapped.reachable(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestARejectedMemberKubeconfigEditStopsTheOldConnection(t *testing.T) {
	api := newFakeMemberAPI(t)
	registry := connectedRegistry(t, time.Second)
	registry.upsert(labelledSecret(registry, "1", api.kubeconfig()))
	awaitMember(t, registry, "connected", func(m *member) bool { return m.err == nil })
	for api.opened.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	rejected := memberKubeconfig("    insecure-skip-tls-verify: true", "    tokenFile: "+file)

	registry.upsert(labelledSecret(registry, "2", rejected))

	m := awaitMember(t, registry, "rejected", func(m *member) bool { return m.err != nil })
	if !strings.Contains(m.err.Error(), "tokenFile is not allowed") {
		t.Fatalf("err = %v", m.err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for api.closed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if api.closed.Load() == 0 {
		t.Fatal("the old connection still holds its watch")
	}
}

func memberSecretNamed(registry *memberRegistry, name, version string, kubeconfig []byte) *corev1.Secret {
	secret := labelledSecret(registry, version, kubeconfig)
	secret.Name = name

	return secret
}

func TestASecondSecretForAMemberWithAnUnparseableKubeconfigDoesNotReplaceTheHealthyMember(t *testing.T) {
	api := newFakeMemberAPI(t)
	registry := connectedRegistry(t, time.Second)
	registry.upsert(memberSecretNamed(registry, "member-eu-1", "1", api.kubeconfig()))
	serving := awaitMember(t, registry, "connected", func(m *member) bool { return m.err == nil })

	registry.upsert(memberSecretNamed(registry, "member-eu-2", "1", []byte("not a kubeconfig")))

	time.Sleep(500 * time.Millisecond)
	if m, _ := registry.get("eu"); m != serving || m.err != nil {
		t.Fatalf("the healthy member was replaced: %v", m.err)
	}
}

func TestADeletedSecondSecretStopsRetryingAndCannotReplaceTheHealthyMember(t *testing.T) {
	api := newFakeMemberAPI(t)
	registry := connectedRegistry(t, time.Second)
	registry.upsert(memberSecretNamed(registry, "member-eu-1", "1", api.kubeconfig()))
	serving := awaitMember(t, registry, "connected", func(m *member) bool { return m.err == nil })
	down := memberSecretNamed(registry, "member-eu-2", "1", []byte(strings.ReplaceAll(string(api.kubeconfig()), api.server.URL, hangingServer(t))))
	registry.upsert(down)

	registry.remove(down)

	registry.mu.RLock()
	pending := registry.attempts["eu"]
	registry.mu.RUnlock()
	if pending != nil && pending.secret == down.Name {
		t.Fatal("an attempt outlives the deleted Secret")
	}
	if m, _ := registry.get("eu"); m != serving {
		t.Fatal("the deleted Secret replaced the healthy member")
	}
}

func TestAKindMissingInAMemberDoesNotBlockTheWatchesOfTheKindsAfterIt(t *testing.T) {
	api := newFakeMemberAPI(t)
	registry := newMemberRegistry(nil, scheme.Scheme, "operators", "acme")
	registry.timeout = time.Second
	registry.ctx = t.Context()
	registry.insecure = true
	kinds := []memberKind{{typ: "*v1.ConfigMap", new: func() client.Object { return &corev1.ConfigMap{} }}}
	missing := memberRead{typ: "*v1.Secret", new: func() client.Object { return &corev1.Secret{} }, watch: true}
	if _, err := registry.subscribe("acme.test", "Cache", kinds, []memberRead{missing}, newReadTracker()); err != nil {
		t.Fatal(err)
	}

	registry.upsert(labelledSecret(registry, "1", api.kubeconfig()))

	deadline := time.Now().Add(5 * time.Second)
	for api.opened.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if api.opened.Load() == 0 {
		t.Fatal("the ConfigMap watch never started behind the missing kind")
	}
}

func TestAMemberWhoseDiscoveryStallsFailsToConnectWithinTheMemberTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = fmt.Fprint(w, `{"major":"1","minor":"30"}`)

			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	registry := connectedRegistry(t, 300*time.Millisecond)
	api := newFakeMemberAPI(t)
	kubeconfig := strings.ReplaceAll(string(api.kubeconfig()), api.server.URL, server.URL)
	done := make(chan *member, 1)
	go func() {
		m, _ := registry.connect("eu", &corev1.Secret{Name: "member-eu", Data: map[string][]byte{memberKubeconfigKey: []byte(kubeconfig)}})
		done <- m
	}()

	select {
	case m := <-done:
		t.Cleanup(m.stop)
		if m.err == nil {
			t.Fatal("a member with a stalled discovery connected")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the connection waits on a stalled discovery with no limit")
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func TestASecondSecretForAMemberIsLoggedAndIgnoredWhileTheFirstRetriesAnEditAndTakesOverWhenTheFirstIsDeleted(t *testing.T) {
	logs := &lockedBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	old, next, spare := newFakeMemberAPI(t), newFakeMemberAPI(t), newFakeMemberAPI(t)
	registry := connectedRegistry(t, 300*time.Millisecond)
	first := memberSecretNamed(registry, "member-eu-1", "1", old.kubeconfig())
	second := memberSecretNamed(registry, "member-eu-2", "1", spare.kubeconfig())
	registry.secrets = listOnly{list: func(_ context.Context, list client.ObjectList, _ ...client.ListOption) error {
		list.(*corev1.SecretList).Items = []corev1.Secret{*second}

		return nil
	}}
	registry.upsert(first)
	serving := awaitMember(t, registry, "connected", func(m *member) bool { return m.err == nil })
	slow := memberSecretNamed(registry, "member-eu-1", "2", []byte(strings.ReplaceAll(string(old.kubeconfig()), old.server.URL, hangingServer(t))))
	registry.upsert(slow)

	registry.upsert(second)

	registry.mu.RLock()
	pending := registry.attempts["eu"]
	registry.mu.RUnlock()
	if pending == nil || pending.secret != "member-eu-1" {
		t.Fatalf("the retry of the first Secret was replaced: %+v", pending)
	}
	if got := logs.String(); !strings.Contains(got, "member-eu-1") || !strings.Contains(got, "member-eu-2") || !strings.Contains(got, "level=ERROR") {
		t.Fatalf("log = %q", got)
	}
	registry.upsert(memberSecretNamed(registry, "member-eu-1", "3", next.kubeconfig()))
	edited := awaitMember(t, registry, "served the edited Secret", func(m *member) bool { return m != serving && m.err == nil && m.version == "3" })
	if edited.secret != "member-eu-1" {
		t.Fatalf("served by %s", edited.secret)
	}

	registry.remove(memberSecretNamed(registry, "member-eu-1", "3", nil))

	awaitMember(t, registry, "taken over by the second Secret", func(m *member) bool { return m.secret == "member-eu-2" && m.err == nil })
}
