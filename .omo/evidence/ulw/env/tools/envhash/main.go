package main

import (
	"fmt"
	"os"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

func main() {
	hash, err := authz.HashPassword(os.Getenv("GATE_PASSWORD"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "hash:", err)
		os.Exit(1)
	}
	fmt.Print(hash)
}
