package operator_test

import (
	"regexp"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan"
)

var tempRoot = regexp.MustCompile(`\S*/\d{3}/`)

func matchStderr(t *testing.T, code int, stderr string) {
	t.Helper()
	if code != 1 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, tempRoot.ReplaceAllString(stderr, "<root>/"))
}

func TestAMisspelledCommandNamesTheCommandItLooksLike(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{}, "migrat")

	matchStderr(t, code, stderr)
}

func TestACommandThatLooksLikeNothingPointsToTheList(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{}, "zzzzzz")

	matchStderr(t, code, stderr)
}

func TestMakeResourceWithABadNameSaysWhatANameLooksLike(t *testing.T) {
	projectWithoutResources(t)

	code, _, stderr := execute(t, operator.Options{}, "make:resource", "bad-name", "--group=db.acme.io")

	matchStderr(t, code, stderr)
}

func TestMakeResourceTwiceSaysTheFileExists(t *testing.T) {
	projectWithoutResources(t)
	if code, _, stderr := execute(t, operator.Options{}, "make:resource", "Widget", "--group=db.acme.io"); code != 0 {
		t.Fatalf("first run: code = %d, stderr = %q", code, stderr)
	}

	code, _, stderr := execute(t, operator.Options{}, "make:resource", "Widget", "--group=db.acme.io")

	matchStderr(t, code, stderr)
}

func TestMakeResourceOutsideAProjectSaysToCreateOne(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, stderr := execute(t, operator.Options{}, "make:resource", "Widget", "--group=db.acme.io")

	matchStderr(t, code, stderr)
}

func TestMakeSettingsWithAKindThatIsNotSettingsSaysWhatToName(t *testing.T) {
	projectWithoutResources(t)

	code, _, stderr := execute(t, operator.Options{}, "make:settings", "Tuning", "--group=db.acme.io")

	matchStderr(t, code, stderr)
}

func TestMakeVersionOfAnUnknownKindSaysToCreateIt(t *testing.T) {
	projectWithoutResources(t)
	if code, _, stderr := execute(t, operator.Options{}, "make:resource", "Widget", "--group=db.acme.io"); code != 0 {
		t.Fatalf("make:resource: code = %d, stderr = %q", code, stderr)
	}

	code, _, stderr := execute(t, operator.Options{}, "make:version", "v2", "Nope")

	matchStderr(t, code, stderr)
}

func TestMakeVersionWithAVersionThatIsNotNewerSaysToPickANewerOne(t *testing.T) {
	projectWithoutResources(t)
	if code, _, stderr := execute(t, operator.Options{}, "make:resource", "Widget", "--group=db.acme.io"); code != 0 {
		t.Fatalf("make:resource: code = %d, stderr = %q", code, stderr)
	}

	code, _, stderr := execute(t, operator.Options{}, "make:version", "v1", "Widget")

	matchStderr(t, code, stderr)
}
