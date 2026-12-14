package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("upstreamsync", flag.ContinueOnError)
	root := fs.String("root", ".", "framework directory holding UPSTREAM")
	source := fs.String("source", "", "repository to fetch from instead of the one in UPSTREAM")
	latest := fs.String("latest", "", "branch of the repository to move UPSTREAM to before syncing, such as 0.x")
	checkOnly := fs.Bool("check", false, "verify copied paths against the recorded checksums, offline")
	recordOnly := fs.Bool("record", false, "record checksums of the working tree without fetching")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case *checkOnly:
		differing, err := check(*root)
		if err != nil {
			return err
		}
		if len(differing) > 0 {
			for _, p := range differing {
				fmt.Fprintf(os.Stderr, "differs from upstream copy: %s\n", p)
			}
			return fmt.Errorf("%d copied paths differ from their recorded checksums", len(differing))
		}
		return nil
	case *recordOnly:
		return record(*root)
	default:
		return runSync(*root, *source, *latest)
	}
}
