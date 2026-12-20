// Command none links only the none decoder, for binary size and cold-start
// measurements. It decodes the file given as argument once and prints the
// time spent in main and the number of side-channel entries.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/databricks/cli/bundle/config"

	"go.yaml.in/yaml/v4"
)

func main() {
	start := time.Now()
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		panic(err)
	}
	var root config.Root
	n := 0
	_ = doc
	fmt.Println(time.Since(start).Nanoseconds(), n, root.Bundle.Name)
}
