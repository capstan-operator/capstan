// Package jsontag reads the json tag of a struct field the way the schema generator and the rule locator both need.
package jsontag

import (
	"reflect"
	"strings"
)

type Tag struct {
	Name   string
	Opts   string
	Skip   bool
	Inline bool
}

func Parse(sf reflect.StructField) Tag {
	raw := sf.Tag.Get("json")
	if raw == "-" {
		return Tag{Skip: true}
	}
	name, opts, _ := strings.Cut(raw, ",")
	t := Tag{Name: name, Opts: opts, Inline: opts == "inline" || sf.Anonymous && name == ""}
	if t.Name == "" {
		t.Name = sf.Name
	}

	return t
}

func (t Tag) Optional() bool {
	return strings.Contains(t.Opts, "omitempty") || strings.Contains(t.Opts, "omitzero")
}
