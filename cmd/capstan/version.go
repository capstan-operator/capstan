package main

import (
	"fmt"
	"runtime/debug"
)

var version = "dev"

func installedVersion() string {
	if version != "dev" {
		return version
	}

	return buildInfoVersion()
}

func buildInfoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "(devel)" {
		return ""
	}

	return info.Main.Version
}

func printVersion() int {
	current := installedVersion()
	if current == "" {
		current = "dev"
	}
	fmt.Println("capstan", current)

	return 0
}
