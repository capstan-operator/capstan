package jsontag_test

import (
	"reflect"
	"testing"

	"github.com/capstan-operator/capstan/internal/jsontag"
)

type tagged struct {
	Plain   int
	Renamed int      `json:"renamed,omitempty"`
	Hidden  int      `json:"-"`
	Zeroed  int      `json:",omitzero"`
	Inlined struct{} `json:",inline"`
	Embedded
}

type Embedded struct{}

func TestATagIsReadTheSameWayForEveryField(t *testing.T) {
	want := map[string]jsontag.Tag{
		"Plain":    {Name: "Plain"},
		"Renamed":  {Name: "renamed", Opts: "omitempty"},
		"Hidden":   {Skip: true},
		"Zeroed":   {Name: "Zeroed", Opts: "omitzero"},
		"Inlined":  {Name: "Inlined", Opts: "inline", Inline: true},
		"Embedded": {Name: "Embedded", Inline: true},
	}

	for name, tag := range want {
		sf, _ := reflect.TypeFor[tagged]().FieldByName(name)
		if got := jsontag.Parse(sf); got != tag {
			t.Errorf("%s = %+v, want %+v", name, got, tag)
		}
	}
}

func TestOmitEmptyAndOmitZeroMakeAFieldOptional(t *testing.T) {
	for name, optional := range map[string]bool{"Plain": false, "Renamed": true, "Zeroed": true} {
		sf, _ := reflect.TypeFor[tagged]().FieldByName(name)
		if got := jsontag.Parse(sf).Optional(); got != optional {
			t.Errorf("%s optional = %v, want %v", name, got, optional)
		}
	}
}
