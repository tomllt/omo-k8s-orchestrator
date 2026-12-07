// Command contractgen renders the frozen v1.0 contract artifacts: the Go
// fixture documents under internal/contract/fixtures and the console
// TypeScript types. Output is deterministic; run it from the repository root
// or pass -root.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

func main() {
	root := flag.String("root", "", "repository root (default: nearest ancestor containing .omo/prd)")
	check := flag.Bool("check", false, "verify committed artifacts are current without writing")
	flag.Parse()

	resolved, err := resolveRoot(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "contractgen: %v\n", err)
		os.Exit(1)
	}

	if *check {
		problems, err := contract.CheckGenerated(resolved)
		if err != nil {
			fmt.Fprintf(os.Stderr, "contractgen: %v\n", err)
			os.Exit(1)
		}
		if len(problems) > 0 {
			for _, problem := range problems {
				fmt.Fprintf(os.Stderr, "STALE %s\n", problem)
			}
			os.Exit(1)
		}
		for _, path := range contract.GeneratedPaths() {
			fmt.Printf("CURRENT %s\n", path)
		}
		return
	}

	if err := contract.WriteGenerated(resolved); err != nil {
		fmt.Fprintf(os.Stderr, "contractgen: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("root %s\n", resolved)
	for _, path := range contract.GeneratedPaths() {
		fmt.Printf("WROTE %s\n", path)
	}
}

func resolveRoot(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if info, statErr := os.Stat(filepath.Join(dir, ".omo", "prd")); statErr == nil && info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("repository root not found; pass -root")
		}
		dir = parent
	}
}
