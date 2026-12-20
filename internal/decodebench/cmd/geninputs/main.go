// Command geninputs writes the benchmark and malformed inputs to a directory.
package main

import (
	"flag"
	"os"
	"path/filepath"

	"github.com/databricks/cli/internal/decodebench/inputs"
)

func main() {
	dir := flag.String("dir", "testdata", "output directory")
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		panic(err)
	}
	for _, in := range append(inputs.All(), inputs.Malformed()...) {
		if err := os.WriteFile(filepath.Join(*dir, in.Name+".yml"), in.Data, 0o644); err != nil {
			panic(err)
		}
	}
}
