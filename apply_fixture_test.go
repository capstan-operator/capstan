package operator

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	"github.com/capstan-operator/capstan/console"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

type Database struct {
	Resource
	Spec   DatabaseSpec `json:"spec"`
	Status Status       `json:"status,omitempty"`
}

func (d *Database) DeepCopyObject() runtime.Object { return Copy(d) }

func (*Database) Schema(s *apiextensionsv1.JSONSchemaProps) {
	s.Description = "A managed database. The operator creates its storage."
}

type DatabaseSpec struct {
	Engine   string            `json:"engine"`
	Replicas int32             `json:"replicas"`
	Storage  StorageSpec       `json:"storage"`
	Backup   *BackupSpec       `json:"backup,omitempty"`
	Schemas  []SchemaSpec      `json:"schemas,omitempty"`
	Tags     []string          `json:"tags,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Paused   bool              `json:"paused,omitempty"`
}

func (s *DatabaseSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Engine, ruleschema.In("postgres", "mysql")),
		ruleschema.Field(&s.Replicas, ruleschema.Min(1), ruleschema.Max(9), ruleschema.Default(1)),
		ruleschema.Field(&s.Tags, ruleschema.Max(3)),
	)
}

type StorageSpec struct {
	Size  resource.Quantity `json:"size"`
	Class string            `json:"class"`
}

func (s *StorageSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Size, ruleschema.Default("10Gi")),
		ruleschema.Field(&s.Class, ruleschema.Pattern(`^[a-z][a-z0-9-]*$`)),
	)
}

type BackupSpec struct {
	Keep   int `json:"keep"`
	Hourly int `json:"hourly"`
}

func (s *BackupSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Keep, ruleschema.Min(1)),
		ruleschema.Field(&s.Hourly, ruleschema.Min(0)),
		ruleschema.CEL("self.keep >= self.hourly", "keep must be at least hourly"),
	)
}

type SchemaSpec struct {
	Name  string `json:"name"`
	Owner string `json:"owner,omitempty"`
}

type Timer struct {
	Resource
	Spec   TimerSpec `json:"spec"`
	Status Status    `json:"status,omitempty"`
}

func (t *Timer) DeepCopyObject() runtime.Object { return Copy(t) }

type TimerSpec struct {
	Every metav1.Duration `json:"every"`
}

var applyOptions = Options{Resources: []Kind{
	KindOf(schema.GroupVersion{Group: "apply.example.com", Version: "v1"}, &Database{}),
	KindOf(schema.GroupVersion{Group: "apply.example.com", Version: "v1"}, &Timer{}),
}}

type applyTest struct {
	dir    string
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func newApplyTest(t *testing.T) *applyTest { return &applyTest{dir: t.TempDir()} }

func noCluster(clusterFlags) (*rest.Config, error) { return nil, errors.New("no cluster in this test") }

func (a *applyTest) run(t *testing.T, input string, args ...string) error {
	t.Helper()
	c := console.New(strings.NewReader(input), &a.stdout, &a.stderr)
	c.Args = args

	return apply{applyOptions}.runWith(context.Background(), c, clusterSetup{dir: a.dir, restCfg: noCluster})
}

func (a *applyTest) runWithoutTerminal(t *testing.T, args ...string) error {
	t.Helper()
	c := console.New(nil, &a.stdout, &a.stderr)
	c.Args = args

	return apply{applyOptions}.runWith(context.Background(), c, clusterSetup{dir: a.dir, restCfg: noCluster})
}
