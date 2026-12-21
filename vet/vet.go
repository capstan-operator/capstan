// Package vet holds the go/analysis analyzers that check the rules the compiler cannot check in operator code.
package vet

import "golang.org/x/tools/go/analysis"

// Analyzers returns every capstan analyzer.
func Analyzers() []*analysis.Analyzer {
	return []*analysis.Analyzer{Writes, Clock, Reads, Goroutines, Secrets}
}
