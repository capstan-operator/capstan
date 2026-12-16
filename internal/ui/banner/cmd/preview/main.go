package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/capstan-operator/capstan/internal/ui/banner"
)

func main() {
	version := flag.String("version", "0.1.0", "version written into the art")
	flag.Parse()

	if !banner.Play(context.Background(), os.Stdout, *version) {
		fmt.Fprintln(os.Stderr, "banner not drawn")
		os.Exit(1)
	}
	fmt.Println("done")
}
