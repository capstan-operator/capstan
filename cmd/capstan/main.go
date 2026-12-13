package main

import (
	"fmt"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(help)
		return 0
	}
	if args[0] == "new" {
		return newProject(args[1:])
	}
	if args[0] == "dev" {
		return dev(args[1:])
	}
	if args[0] == "--" {
		args = args[1:]
	}
	return forward(args)
}

const help = `Capstan CLI

Usage:
  capstan new <name>      Create a new operator project
  capstan dev             Run the operator against a cluster from your kubeconfig and rebuild on change
  capstan explain [<kind>/<name>]  Say why an object is in its state
  capstan <command> ...   Run a command of the current project

Every command other than "new" and "dev", such as "explain", goes to the project's own binary.
Run "capstan about" inside a project for its details.
`
