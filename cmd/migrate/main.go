package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	dryRun := flag.Bool("dry-run", true, "Run Obsidian vault migration scan without writing files")
	flag.Parse()

	if *dryRun {
		fmt.Fprintln(os.Stdout, "Brain Dump Obsidian Migration CLI (dry-run ready — Phase 4 pipeline)")
		return
	}
}
