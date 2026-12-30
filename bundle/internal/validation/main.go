package main

import (
	"log"
)

// This package is meant to be run from the root of the CLI repo. It generates the
// resource iterators (bundle/config/resources_iterate.go). The required, enum and strings
// walks are not generated: they walk by the cached struct information of libs/structs/structinfo
// (bundle/config/walk).
func main() {
	err := generateResourcesIterate("bundle/config/resources_iterate.go")
	if err != nil {
		log.Fatalf("Error generating walkers: %v", err)
	}
}
