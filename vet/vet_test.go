package vet_test

import (
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/capstan-operator/capstan/vet"
)

func TestAnalyzersReportOnlyWhatTheirRuleForbids(t *testing.T) {
	for _, a := range []*analysis.Analyzer{vet.Writes, vet.Clock, vet.Reads, vet.Goroutines, vet.Secrets} {
		t.Run(a.Name, func(t *testing.T) {
			analysistest.Run(t, "..", a, "./vet/testdata/"+a.Name)
		})
	}
}
