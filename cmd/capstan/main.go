package main

import (
	"fmt"
	"os"

	"github.com/capstan-operator/capstan/internal/diag"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 || args[0] != "self-update" {
		checkForUpdate(os.Stderr)
	}
	os.Exit(run(args))
}

func fail(err error) {
	diag.Render(os.Stderr, err, diag.Color(os.Stderr))
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "list" {
		return list()
	}
	if args[0] == "-h" || args[0] == "--help" {
		fmt.Print(help)
		return 0
	}
	if args[0] == "version" || args[0] == "--version" {
		return printVersion()
	}
	if args[0] == "new" {
		return newProject(args[1:])
	}
	if args[0] == "self-update" {
		return selfUpdate(args[1:])
	}
	if args[0] == "dev" {
		return dev(args[1:])
	}
	if args[0] == "--" {
		args = args[1:]
	}
	return forward(args)
}

func list() int {
	if _, err := findRoot(); err != nil {
		fmt.Print(help)
		fmt.Println("\nThe commands of your project, including your own, appear when you run capstan inside a project.")
		return 0
	}
	fmt.Print(cliCommands)
	fmt.Println()
	return forward(nil)
}

const cliCommands = `Capstan CLI

Usage:
  capstan new <name>      Create a new operator project
  capstan dev             Run the operator against a cluster from your kubeconfig and rebuild on change
  capstan self-update     Update capstan to the latest release
  capstan version         Print the CLI version
  capstan <command> ...   Run a command of the current project
`

const help = cliCommands + `
Project commands:
  about                   Show the operator name, group and kinds
  make:resource <Kind>    Add a resource, its reconcile, factory and tests
  make:settings <Name>    Add settings an admin edits live
  make:version <v> <Kind> Add an API version of a resource
  build                   Write the CRDs, RBAC and webhook manifests
  migrate                 Rewrite stored objects after a new version
  run                     Run the operator
  explain [<kind>/<name>] Say why an object is in its state
  install                 Apply the CRDs to the current cluster
  schedule:list           List the scheduled tasks and their next run

Every command other than "new", "dev", "self-update" and "version" goes to the project's own binary.
Run "capstan about" inside a project for its details.
`
