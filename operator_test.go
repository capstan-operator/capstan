package operator_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
)

type settings struct{ Addr string }

type failing struct{ err error }

func (failing) Name() string                                  { return "fail" }
func (failing) Description() string                           { return "Always fails" }
func (f failing) Run(context.Context, *console.Console) error { return f.err }

type reading struct{}

func (reading) Name() string        { return "addr" }
func (reading) Description() string { return "Print the configured address" }
func (reading) Run(ctx context.Context, c *console.Console) error {
	c.Line(operator.ServicesOf[*settings](ctx).Addr)
	return nil
}

func execute(t *testing.T, opts operator.Options, args ...string) (int, string, string) {
	t.Helper()

	return executeWithInput(t, strings.NewReader(""), opts, args...)
}

func executeWithInput(t *testing.T, stdin io.Reader, opts operator.Options, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := operator.Execute(t.Context(), opts, args, stdin, &stdout, &stderr)

	return code, stdout.String(), stderr.String()
}

func TestUnknownCommandNamesItAndExitsWithOne(t *testing.T) {
	code, stdout, stderr := execute(t, operator.Options{}, "nope")

	if code != 1 || stdout != "" || !strings.Contains(stderr, `unknown command "nope"`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestAboutPrintsTheNameAndTheGroup(t *testing.T) {
	code, stdout, _ := execute(t, operator.Options{Name: "sessions", Group: "cache.example.com"}, "about")

	if code != 0 || !strings.Contains(stdout, "sessions") || !strings.Contains(stdout, "cache.example.com") {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
}

func TestNoCommandListsTheBuiltInAndTheOwnCommands(t *testing.T) {
	code, stdout, _ := execute(t, operator.Options{Commands: []operator.Command{reading{}}})

	if code != 0 || !strings.Contains(stdout, "about") || !strings.Contains(stdout, "addr") {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
}

func TestTheListCommandListsInstallScheduleListAndTheOwnCommands(t *testing.T) {
	code, stdout, _ := execute(t, operator.Options{Commands: []operator.Command{reading{}}}, "list")

	if code != 0 {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
	for _, want := range []string{"install", "schedule:list", "addr"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in %q", want, stdout)
		}
	}
}

func TestACommandReadsTheServicesBuiltFromTheEnvironment(t *testing.T) {
	t.Setenv("ADDR", ":9090")
	opts := operator.Options{
		Services: operator.BuildServices(func(env *operator.Env, _ *operator.App) settings {
			return settings{Addr: env.String("ADDR", ":80")}
		}),
		Commands: []operator.Command{reading{}},
	}

	code, stdout, _ := execute(t, opts, "addr")

	if code != 0 || strings.TrimSpace(stdout) != ":9090" {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
}

func TestServicesOfAValueTypeReturnsACopyOfTheBuiltServices(t *testing.T) {
	ctx := operator.WithServices(t.Context(), &settings{Addr: ":1"})

	if got := operator.ServicesOf[settings](ctx); got.Addr != ":1" {
		t.Fatalf("Addr = %q", got.Addr)
	}
}

func TestAConstructorThatReturnsAPointerBuildsServicesFoundByThePointerType(t *testing.T) {
	t.Setenv("ADDR", ":9091")
	opts := operator.Options{
		Services: operator.BuildServices(func(env *operator.Env, _ *operator.App) *settings {
			return &settings{Addr: env.String("ADDR", ":80")}
		}),
		Commands: []operator.Command{reading{}},
	}

	code, stdout, stderr := execute(t, opts, "addr")

	if code != 0 || strings.TrimSpace(stdout) != ":9091" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestServicesOfPanicsWhenNoServicesOfThatTypeWereBuilt(t *testing.T) {
	ctx := operator.NewContext(t.Context())

	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic")
		}
	}()
	operator.ServicesOf[*settings](ctx)
}

func TestABadVariableStopsTheOperatorBeforeTheCommandAndNamesEveryProblem(t *testing.T) {
	t.Setenv("TIMEOUT", "soon")
	t.Setenv("RETRIES", "many")
	opts := operator.Options{
		Services: operator.BuildServices(func(env *operator.Env, _ *operator.App) settings {
			env.Duration("TIMEOUT", time.Second)
			env.Int("RETRIES", 1)

			return settings{}
		}),
		Commands: []operator.Command{reading{}},
	}

	code, stdout, stderr := execute(t, opts, "addr")

	if code != 1 || stdout != "" || !strings.Contains(stderr, "TIMEOUT") || !strings.Contains(stderr, "RETRIES") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestAMissingTokenFileStopsTheOperatorBeforeTheCommandAndNamesTheKey(t *testing.T) {
	t.Setenv("API_TOKEN_FILE", filepath.Join(t.TempDir(), "gone"))
	opts := operator.Options{
		Services: operator.BuildServices(func(env *operator.Env, _ *operator.App) settings {
			env.File("API_TOKEN_FILE")

			return settings{}
		}),
		Commands: []operator.Command{reading{}},
	}

	code, stdout, stderr := execute(t, opts, "addr")

	if code != 1 || stdout != "" || !strings.Contains(stderr, "API_TOKEN_FILE") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestLogLevelComesFromTheEnvironmentAndConfigureCanChangeIt(t *testing.T) {
	t.Setenv("LOG_LEVEL", "debug")
	var seen, final slog.Level
	opts := operator.Options{
		Configure: func(cfg *operator.Config) {
			seen = cfg.Log.Level
			cfg.Controllers.Concurrency = 4
			final = cfg.Log.Level
		},
		Controllers: func(_ *operator.Router, cfg *operator.Config) {
			if cfg.Controllers.Concurrency != 4 {
				t.Errorf("Concurrency = %d, want the value Configure set", cfg.Controllers.Concurrency)
			}
		},
	}

	if code, _, stderr := execute(t, opts, "about"); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if _, err := operator.Rules(opts); err != nil {
		t.Fatal(err)
	}

	if seen != slog.LevelDebug || final != slog.LevelDebug {
		t.Fatalf("level seen by Configure = %v, want debug", seen)
	}
}

func TestABadLogLevelStopsTheOperator(t *testing.T) {
	t.Setenv("LOG_LEVEL", "loud")

	code, _, stderr := execute(t, operator.Options{}, "about")

	if code != 1 || !strings.Contains(stderr, "LOG_LEVEL") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestCommandErrorIsPrintedAndExitsWithOne(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{Commands: []operator.Command{failing{errors.New("boom")}}}, "fail")

	if code != 1 || !strings.Contains(stderr, "boom") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestExitErrorSetsTheStatus(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{Commands: []operator.Command{failing{console.Exit(3)}}}, "fail")

	if code != 3 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestReconcileAndOwnsBuildAControllerThatRecordsTheOwnedKinds(t *testing.T) {
	var b *operator.Binding
	_, err := operator.Rules(operator.Options{Controllers: func(c *operator.Router, _ *operator.Config) {
		b = c.Reconcile(func(*operator.Request, *corev1.ConfigMap) *operator.Result { return operator.Apply() }).
			Owns[appsv1.StatefulSet]().
			Owns[corev1.Service]()
	}})
	if err != nil {
		t.Fatal(err)
	}

	got := b.OwnedKinds()
	if len(got) != 2 || got[0].Name() != "StatefulSet" || got[1].Name() != "Service" {
		t.Fatalf("owned kinds = %v", got)
	}
}

const bootstrapFile = "package bootstrap\n\nimport \"operator\"\n\nfunc Options() operator.Options {\n\treturn operator.Options{Name: \"app\", Resources: []operator.Kind{}}\n}\n"

const controllersFile = "package controllers\n\nimport \"operator\"\n\nfunc All(c *operator.Router, cfg *operator.Config) {}\n"

func TestMakeResourceRefusesBadArguments(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no name":        {[]string{"make:resource", "--group=db.acme.io"}, "usage: make:resource NAME"},
		"two names":      {[]string{"make:resource", "A", "B", "--group=db.acme.io"}, "usage: make:resource NAME"},
		"unknown flag":   {[]string{"make:resource", "Database", "--group=db.acme.io", "--nope"}, "unknown flag: --nope"},
		"lowercase kind": {[]string{"make:resource", "database", "--group=db.acme.io"}, "exported Go identifier"},
		"bad version": {
			[]string{"make:resource", "Database", "--group=db.acme.io", "--version=v0"},
			"Kubernetes API version",
		},
		"short equals kind": {[]string{"make:resource", "Database", "--group=db.acme.io", "--short=database"}, "equals the lowercase kind"},
		"flags before name": {[]string{"make:resource", "--group=db.acme.io", "--short=database", "Database"}, "equals the lowercase kind"},
		"outside a project": {[]string{"make:resource", "Database", "--group=db.acme.io"}, "go.mod"},
		"uppercase field":   {[]string{"make:resource", "Database", "--group=db.acme.io", "--field=Greet"}, "must start with a lowercase letter"},
		"field with a dash": {[]string{"make:resource", "Database", "--group=db.acme.io", "--field=my-field"}, "must start with a lowercase letter"},
		"keyword field":     {[]string{"make:resource", "Database", "--group=db.acme.io", "--field=type"}, "Go keyword"},
		"field named rules": {[]string{"make:resource", "Database", "--group=db.acme.io", "--field=rules"}, "clashes with the Rules method"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			code, _, stderr := execute(t, operator.Options{}, tt.args...)

			if code != 1 || !strings.Contains(stderr, tt.want) {
				t.Fatalf("code = %d, stderr = %q, want it to contain %q", code, stderr, tt.want)
			}
		})
	}
}

func TestMakeResourceNamesTheExistingFileAndChangesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	files := map[string]string{
		"go.mod":                     "module app\n",
		"controllers/controllers.go": controllersFile,
		"bootstrap/app.go":           bootstrapFile,
		"api/v1/database.go":         "package v1\n",
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	code, _, stderr := execute(t, operator.Options{}, "make:resource", "Database", "--group=db.acme.io", "--short=db")

	if code != 1 || !strings.Contains(stderr, "api/v1/database.go already exists") {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if _, err := os.Stat("tests"); err == nil {
		t.Fatal("tests/ was written")
	}
	if got, _ := os.ReadFile("controllers/controllers.go"); string(got) != files["controllers/controllers.go"] {
		t.Fatalf("controllers.go changed:\n%s", got)
	}
}

type scriptedAnswers map[string]string

func (a scriptedAnswers) Read([]byte) (int, error) { return 0, io.EOF }

func (a scriptedAnswers) Answer(question string) (string, error) {
	answer, ok := a[question]
	if !ok {
		return "", fmt.Errorf("unexpected question %q", question)
	}

	return answer, nil
}

func projectWithoutResources(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for path, content := range map[string]string{
		"go.mod":                     "module app\n",
		"controllers/controllers.go": controllersFile,
		"bootstrap/app.go":           bootstrapFile,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMakeResourceTakesTheGroupFromGroupversionWhenNoGroupIsGiven(t *testing.T) {
	projectWithoutResources(t)
	if err := os.MkdirAll("api/v1", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("api/v1/groupversion.go", []byte("package v1\n\nvar GroupVersion = schema.GroupVersion{Group: \"db.acme.io\", Version: \"v1\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := execute(t, operator.Options{}, "make:resource", "Database")

	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if _, err := os.Stat("api/v1/database.go"); err != nil {
		t.Fatal(err)
	}
}

func TestMakeResourceAsksForTheGroupWhenInteractiveAndNoGroupversionExists(t *testing.T) {
	projectWithoutResources(t)
	answers := scriptedAnswers{"API group, such as db.acme.io": "db.acme.io"}

	code, _, stderr := executeWithInput(t, answers, operator.Options{}, "make:resource", "Database")

	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	got, err := os.ReadFile("api/v1/groupversion.go")
	if err != nil || !strings.Contains(string(got), "db.acme.io") {
		t.Fatalf("groupversion.go = %q, err = %v", got, err)
	}
}

func TestMakeResourceRefusesAnEmptyAnswerForTheGroup(t *testing.T) {
	projectWithoutResources(t)
	answers := scriptedAnswers{"API group, such as db.acme.io": ""}

	code, _, _ := executeWithInput(t, answers, operator.Options{}, "make:resource", "Database")

	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if _, err := os.Stat("api"); err == nil {
		t.Fatal("api/ was written")
	}
}

func TestMakeResourceFailsWithoutGroupWhenNotInteractiveAndNoGroupversionExists(t *testing.T) {
	projectWithoutResources(t)

	code, _, stderr := executeWithInput(t, nil, operator.Options{}, "make:resource", "Database")

	if code != 1 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, stderr)
}

func TestMakeResourceGroupFlagWinsOverGroupversion(t *testing.T) {
	projectWithoutResources(t)
	if err := os.MkdirAll("api/v1", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("api/v1/groupversion.go", []byte("package v1\n\nvar GroupVersion = schema.GroupVersion{Group: \"db.acme.io\", Version: \"v1\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := execute(t, operator.Options{}, "make:resource", "Database", "--group=other.acme.io")

	if code != 1 || !strings.Contains(stderr, "declares group db.acme.io, but this resource uses group other.acme.io") {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
}

func TestMakeResourceHonorsVersionFlag(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	files := map[string]string{
		"go.mod":                     "module app\n",
		"controllers/controllers.go": controllersFile,
		"bootstrap/app.go":           bootstrapFile,
		"api/v1alpha1/bucket.go":     "package v1alpha1\n",
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	code, _, stderr := execute(
		t,
		operator.Options{},
		"make:resource", "Bucket", "--group=s3.acme.io", "--version=v1alpha1",
	)

	if code != 1 || !strings.Contains(stderr, "api/v1alpha1/bucket.go already exists") {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
}

func TestMakeSettingsWritesTheKindWithTheGroupOfTheProject(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("api/v1", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("api/v1/groupversion.go", []byte("package v1\n\nvar GroupVersion = schema.GroupVersion{Group: \"db.acme.io\", Version: \"v1\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("bootstrap", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("bootstrap/app.go", []byte(bootstrapFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("go.mod", []byte("module app\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, stderr := execute(t, operator.Options{}, "make:settings", "PostgresSettings")

	if !strings.Contains(stderr, "api/v1/postgressettings.go") {
		t.Fatalf("stderr = %q", stderr)
	}
	if _, err := os.Stat("api/v1/postgressettings.go"); err != nil {
		t.Fatal(err)
	}
}

func TestMakeSettingsRefusesBadArguments(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no name":        {[]string{"make:settings"}, "usage: make:settings NAME"},
		"not settings":   {[]string{"make:settings", "Postgres", "--group=db.acme.io"}, "must end in Settings"},
		"unknown flag":   {[]string{"make:settings", "PostgresSettings", "--nope"}, "unknown flag: --nope"},
		"no group known": {[]string{"make:settings", "PostgresSettings"}, "needs an answer"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			code, _, stderr := execute(t, operator.Options{}, tt.args...)

			if code != 1 || !strings.Contains(stderr, tt.want) {
				t.Fatalf("code = %d, stderr = %q, want it to contain %q", code, stderr, tt.want)
			}
		})
	}
}

func TestHelpOnEveryBuiltInCommandPrintsItsUsageAndExitsZeroWithoutReachingACluster(t *testing.T) {
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	commands := []string{"about", "build", "explain", "install", "make:resource", "make:settings", "make:version", "migrate", "run", "schedule:list"}

	for _, command := range commands {
		code, stdout, stderr := execute(t, operator.Options{}, command, "--help")

		if code != 0 || !strings.Contains(stdout, "Usage:\n  capstan "+command) || stderr != "" || strings.Contains(stdout, "help requested") {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", command, code, stdout, stderr)
		}
	}
}

func TestACommandThatReturnsFlagErrHelpExitsZeroAndPrintsNothing(t *testing.T) {
	code, stdout, stderr := execute(t, operator.Options{Commands: []operator.Command{helpful{}}}, "helpful", "--help")

	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

type helpful struct{}

func (helpful) Name() string        { return "helpful" }
func (helpful) Description() string { return "Parses its own flags" }
func (helpful) Run(_ context.Context, c *console.Console) error {
	fs := flag.NewFlagSet("helpful", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	return fs.Parse(c.Args)
}

func TestAMakeCommandOutsideAProjectSaysItIsNotInACapstanProject(t *testing.T) {
	t.Chdir(t.TempDir())
	dir, _ := os.Getwd()

	code, _, stderr := execute(t, operator.Options{}, "make:version", "v2", "Widget")

	if code != 1 {
		t.Fatalf("code=%d", code)
	}
	matchSnapshot(t, strings.ReplaceAll(stderr, dir, "<dir>"))
}

func TestAnUnknownFlagIsAnErrorLineWithTheUsageAsItsHelp(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{}, "migrate", "--nope")

	if code != 1 {
		t.Fatalf("code=%d", code)
	}
	matchSnapshot(t, stderr)
}

func TestAMissingArgumentIsAnErrorLineWithTheUsageAsItsHelp(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{}, "make:version", "v2")

	if code != 1 {
		t.Fatalf("code=%d", code)
	}
	matchSnapshot(t, stderr)
}

func TestAPlainCommandErrorIsOneErrorLine(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{Commands: []operator.Command{failing{errors.New("boom")}}}, "fail")

	if code != 1 || stderr != "error: boom\n" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestHelpStaysAnExitOfZeroWithNoErrorLine(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{}, "migrate", "-h")

	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func matchSnapshot(t *testing.T, text string) {
	t.Helper()
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, text)
}

func TestAboutRendersItsTablesWithoutEscapes(t *testing.T) {
	_, stdout, _ := execute(t, operator.Options{Name: "sessions", Group: "cache.example.com"}, "about")

	snaps.MatchSnapshot(t, withoutLine(stdout, runtime.Version()))
}

func withoutLine(text, containing string) string {
	var kept []string
	for line := range strings.Lines(text) {
		if !strings.Contains(line, containing) {
			kept = append(kept, line)
		}
	}

	return strings.Join(kept, "")
}

func TestTheListCommandRendersItsRowsUnderAHeading(t *testing.T) {
	_, stdout, _ := execute(t, operator.Options{Commands: []operator.Command{reading{}}}, "list")

	snaps.MatchSnapshot(t, stdout)
}

func TestMakeSettingsAsksForTheGroupWhenInteractiveAndNoGroupversionExists(t *testing.T) {
	projectWithoutResources(t)
	answers := scriptedAnswers{"API group, such as db.acme.io": "db.acme.io"}

	code, _, stderr := executeWithInput(t, answers, operator.Options{}, "make:settings", "LimitsSettings")

	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	got, err := os.ReadFile("api/v1/groupversion.go")
	if err != nil || !strings.Contains(string(got), "db.acme.io") {
		t.Fatalf("groupversion.go = %q, err = %v", got, err)
	}
}
