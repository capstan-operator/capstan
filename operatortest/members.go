package operatortest

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/capstan-operator/capstan"
)

// WithMember adds a member cluster with its own API server and registers it with the operator under name.
func WithMember(name string) Option {
	return func(_ testing.TB, s *settings) { s.members = append(s.members, name) }
}

// Member is a member cluster of the test operator.
type Member struct {
	cluster    *Cluster
	name       string
	env        *envtest.Environment
	config     *rest.Config
	client     client.Client
	stop       sync.Once
	secret     *corev1.Secret
	kubeconfig []byte
}

// Member returns the member cluster added with WithMember, and fails the test when there is none with that name.
func (c *Cluster) Member(name string) *Member {
	c.t.Helper()
	c.boot()
	m, ok := c.members[name]
	if !ok {
		c.t.Fatalf("no member %q, add it with WithMember", name)
	}

	return m
}

// WithExtraNamespace adds a namespace that the operator watches, in the cluster and in every member. Cluster.OtherNamespace returns its name.
func WithExtraNamespace() Option {
	return func(_ testing.TB, s *settings) { s.otherNamespace = true }
}

// OtherNamespace returns the name of the namespace added by WithExtraNamespace, and fails the test when there is none.
func (c *Cluster) OtherNamespace() string {
	c.t.Helper()
	c.boot()
	if c.other == "" {
		c.t.Fatal("no other namespace, add it with WithExtraNamespace")
	}

	return c.other
}

func (c *Cluster) createExtraNamespaces() {
	c.t.Helper()
	if !c.hasOther {
		return
	}
	ns := &corev1.Namespace{GenerateName: "extra-"}
	if err := c.client.Create(c.t.Context(), ns); err != nil {
		c.t.Fatalf("create the other namespace: %v", err)
	}
	c.other = ns.Name
	c.t.Cleanup(func() { _ = c.client.Delete(context.WithoutCancel(c.t.Context()), ns) })
	c.opts = c.opts.WithEnv(map[string]string{"WATCH_NAMESPACE": c.namespace + "," + c.other, "POD_NAMESPACE": c.namespace})
}

func (c *Cluster) startMembers() {
	c.t.Helper()
	if len(c.memberNames) == 0 {
		return
	}
	c.members = map[string]*Member{}
	for _, name := range c.memberNames {
		m := &Member{cluster: c, name: name}
		m.start()
		c.members[name] = m
	}
}

func (m *Member) start() {
	t := m.cluster.t
	t.Helper()
	assets, err := assetsDirectory()
	if err != nil {
		t.Fatalf("envtest binaries: %v", err)
	}
	m.env = &envtest.Environment{BinaryAssetsDirectory: assets}
	if m.config, err = m.env.Start(); err != nil {
		t.Fatalf("start member %s: %v", m.name, err)
	}
	t.Cleanup(m.Stop)
	m.installRequired()
	if m.client, err = client.New(m.config, client.Options{Scheme: m.cluster.opts.Scheme()}); err != nil {
		t.Fatalf("client of member %s: %v", m.name, err)
	}
	for _, name := range m.cluster.watched() {
		ns := &corev1.Namespace{Name: name}
		if err := m.client.Create(t.Context(), ns); err != nil {
			t.Fatalf("create the namespace in member %s: %v", m.name, err)
		}
	}

	kubeconfig, err := kubeconfigOf(m.config)
	if err != nil {
		t.Fatalf("kubeconfig of member %s: %v", m.name, err)
	}
	m.kubeconfig = kubeconfig
	m.secret = operator.NewMemberSecret(m.cluster.opts, m.cluster.namespace, m.name, kubeconfig)
	if err := m.cluster.client.Create(t.Context(), m.secret.DeepCopy()); err != nil {
		t.Fatalf("register member %s: %v", m.name, err)
	}
}

func (m *Member) installRequired() {
	t := m.cluster.t
	t.Helper()
	defs, err := requiredDefinitions(m.cluster.opts.RequiredInMembers())
	if err != nil {
		t.Fatalf("required kinds of member %s: %v", m.name, err)
	}
	if len(defs) == 0 {
		return
	}
	crdInstall.Lock()
	defer crdInstall.Unlock()
	if _, err := envtest.InstallCRDs(m.config, envtest.CRDInstallOptions{CRDs: defs}); err != nil {
		t.Fatalf("install the required kinds in member %s: %v", m.name, err)
	}
}

func (m *Member) writeKubeconfig(kubeconfig []byte) {
	t := m.cluster.t
	t.Helper()
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current := &corev1.Secret{}
		if err := m.cluster.client.Get(t.Context(), client.ObjectKeyFromObject(m.secret), current); err != nil {
			return err
		}
		current.Data = map[string][]byte{"kubeconfig": kubeconfig}

		return m.cluster.client.Update(t.Context(), current)
	})
	if err != nil {
		t.Fatalf("write the kubeconfig of member %s: %v", m.name, err)
	}
}

// Disconnect points the kubeconfig of the member at an address that refuses connections, so the operator cannot reach it.
func (m *Member) Disconnect() {
	m.cluster.t.Helper()
	broken := rest.CopyConfig(m.config)
	broken.Host = "https://127.0.0.1:1"
	kubeconfig, err := kubeconfigOf(broken)
	if err != nil {
		m.cluster.t.Fatalf("kubeconfig of member %s: %v", m.name, err)
	}
	m.writeKubeconfig(kubeconfig)
}

// Hang points the kubeconfig of the member at an address that accepts connections and never answers.
func (m *Member) Hang() {
	t := m.cluster.t
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for member %s: %v", m.name, err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range held {
			_ = conn.Close()
		}
	})
	broken := rest.CopyConfig(m.config)
	broken.Host = "https://" + listener.Addr().String()
	kubeconfig, err := kubeconfigOf(broken)
	if err != nil {
		t.Fatalf("kubeconfig of member %s: %v", m.name, err)
	}
	m.writeKubeconfig(kubeconfig)
}

// Limit makes the operator reach the member as a user that holds only these rules, so a read outside them is forbidden.
func (m *Member) Limit(rules ...rbacv1.PolicyRule) {
	t := m.cluster.t
	t.Helper()
	name := "limited-" + m.name
	user, err := m.env.AddUser(envtest.User{Name: name, Groups: []string{name}}, nil)
	if err != nil {
		t.Fatalf("add a user to member %s: %v", m.name, err)
	}
	role := &rbacv1.ClusterRole{Name: name, Rules: rules}
	binding := &rbacv1.ClusterRoleBinding{
		Name:     name,
		RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: name},
		Subjects: []rbacv1.Subject{{APIGroup: "rbac.authorization.k8s.io", Kind: "Group", Name: name}},
	}
	for _, obj := range []client.Object{role, binding} {
		if err := m.client.Create(t.Context(), obj); err != nil {
			t.Fatalf("limit member %s: %v", m.name, err)
		}
	}
	kubeconfig, err := kubeconfigOf(user.Config())
	if err != nil {
		t.Fatalf("kubeconfig of member %s: %v", m.name, err)
	}
	m.writeKubeconfig(kubeconfig)
}

// Reconnect restores the kubeconfig that Disconnect replaced.
func (m *Member) Reconnect() {
	m.cluster.t.Helper()
	m.writeKubeconfig(m.kubeconfig)
}

// Secret returns the Secret that registers the member, as the test created it.
func (m *Member) Secret() *corev1.Secret { return m.secret.DeepCopy() }

// GetIn returns the object of kind T with that name in that namespace of the member once it exists, and fails the test when it does not appear.
func (m *Member) GetIn[T any, PT interface {
	*T
	client.Object
}](namespace, name string) *T {
	c := m.cluster
	c.t.Helper()
	obj := PT(new(T))
	c.eventually(fmt.Sprintf("%T %s/%s to exist in member %s", obj, namespace, name, m.name), func(ctx context.Context) (bool, string) {
		err := m.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)

		return err == nil, fmt.Sprint(err)
	})

	return (*T)(obj)
}

// AssertMissingIn fails the test unless the object of kind T with that name is absent from that namespace of the member, polling until it is.
func (m *Member) AssertMissingIn[T any, PT interface {
	*T
	client.Object
}](namespace, name string) {
	c := m.cluster
	c.t.Helper()
	c.eventually(fmt.Sprintf("%T %s/%s to be absent from member %s", new(T), namespace, name, m.name), func(ctx context.Context) (bool, string) {
		err := m.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, PT(new(T)))

		return apierrors.IsNotFound(err), fmt.Sprint(err)
	})
}

func kubeconfigOf(cfg *rest.Config) ([]byte, error) {
	config := clientcmdapi.NewConfig()
	config.Clusters["member"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	config.AuthInfos["member"] = &clientcmdapi.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData}
	config.Contexts["member"] = &clientcmdapi.Context{Cluster: "member", AuthInfo: "member"}
	config.CurrentContext = "member"

	return clientcmd.Write(*config)
}

// Stop shuts the API server of the member down, so the operator cannot reach it.
func (m *Member) Stop() {
	m.stop.Do(func() {
		if err := m.env.Stop(); err != nil {
			m.cluster.t.Logf("stop member %s: %v", m.name, err)
		}
	})
}

// Client returns the direct API client of the member.
func (m *Member) Client() client.Client { return m.client }

func (m *Member) keyOf(obj client.Object, name string) client.ObjectKey {
	namespaced, err := m.client.IsObjectNamespaced(obj)
	if err != nil {
		m.cluster.t.Fatalf("scope of %T in member %s: %v", obj, m.name, err)
	}
	if !namespaced {
		return client.ObjectKey{Name: name}
	}

	return client.ObjectKey{Namespace: m.cluster.namespace, Name: name}
}

// Get returns the object of kind T with that name in the test namespace of the member once it exists, and fails the test when it does not appear.
func (m *Member) Get[T any, PT interface {
	*T
	client.Object
}](name string) *T {
	c := m.cluster
	c.t.Helper()
	obj := PT(new(T))
	c.eventually(fmt.Sprintf("%T %q to exist in member %s", obj, name, m.name), func(ctx context.Context) (bool, string) {
		err := m.client.Get(ctx, m.keyOf(obj, name), obj)

		return err == nil, fmt.Sprint(err)
	})

	return (*T)(obj)
}

// AssertExists fails the test unless an object of kind T with that name exists in the test namespace of the member.
func (m *Member) AssertExists[T any, PT interface {
	*T
	client.Object
}](name string) {
	m.cluster.t.Helper()
	m.Get[T, PT](name)
}

// AssertMissing fails the test unless the object of kind T with that name is absent from the test namespace of the member, polling until it is.
func (m *Member) AssertMissing[T any, PT interface {
	*T
	client.Object
}](name string) {
	c := m.cluster
	c.t.Helper()
	c.eventually(fmt.Sprintf("%T %q to be absent from member %s", new(T), name, m.name), func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		err := m.client.Get(ctx, m.keyOf(obj, name), obj)

		return apierrors.IsNotFound(err), fmt.Sprint(err)
	})
}

// AssertThat fails the test unless check holds for the object of kind T in the member, polling until it does.
func (m *Member) AssertThat[T any, PT interface {
	*T
	client.Object
}](name, what string, check func(*T) bool) {
	c := m.cluster
	c.t.Helper()
	c.eventually(fmt.Sprintf("%T %q in member %s to have %s", new(T), name, m.name, what), func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		if err := m.client.Get(ctx, m.keyOf(obj, name), obj); err != nil {
			return false, err.Error()
		}

		return check((*T)(obj)), fmt.Sprintf("%+v", obj)
	})
}

// Update reads the object of kind T, applies change and writes it back to the member, retrying on conflict.
func (m *Member) Update[T any, PT interface {
	*T
	client.Object
}](name string, change func(*T)) {
	m.cluster.t.Helper()
	m.Get[T, PT](name)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj := PT(new(T))
		if err := m.client.Get(m.cluster.t.Context(), m.keyOf(obj, name), obj); err != nil {
			return err
		}
		change((*T)(obj))

		return m.client.Update(m.cluster.t.Context(), obj)
	})
	if err != nil {
		m.cluster.t.Fatalf("update %T %s in member %s: %v", new(T), name, m.name, err)
	}
}

func (c *Cluster) watched() []string {
	if c.other == "" {
		return []string{c.namespace}
	}

	return []string{c.namespace, c.other}
}
