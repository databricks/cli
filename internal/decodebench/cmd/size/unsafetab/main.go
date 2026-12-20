// Command unsafetab links only the unsafetab decoder, for binary size and cold-start
// measurements. It decodes the file given as argument once and prints the
// time spent in main and the number of side-channel entries.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/unsafetab"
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
	res := unsafetab.Decode("databricks.yml", &doc, &root)
	n = len(res.Entries)
	fmt.Println(time.Since(start).Nanoseconds(), n, root.Bundle.Name)
}
