// Command cmd dumps the materialized config of every acceptance test, and reports how two
// dumps differ. The pull request workflow dumps the base and the head of a pull request, each
// with its own code, and posts the report as a comment. Run it from the repo root:
//
//	go run ./acceptance/internal/configdiff/cmd dump > head.json
//	go run ./acceptance/internal/configdiff/cmd report base.json head.json
//
// The report is empty when nothing changed.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/databricks/cli/acceptance/internal/configdiff"
)

func main() {
	if len(os.Args) < 2 {
		fatalf("usage: cmd dump | cmd report BASE.json HEAD.json")
	}
	switch os.Args[1] {
	case "dump":
		if len(os.Args) != 2 {
			fatalf("usage: cmd dump")
		}
		dump()
	case "report":
		if len(os.Args) != 4 {
			fatalf("usage: cmd report BASE.json HEAD.json")
		}
		fmt.Print(configdiff.Report(read(os.Args[2]), read(os.Args[3])))
	default:
		fatalf("unknown subcommand %q", os.Args[1])
	}
}

func dump() {
	if err := os.Chdir("acceptance"); err != nil {
		fatalf("run from the repo root: %s", err)
	}
	configs, err := configdiff.Dump()
	if err != nil {
		fatalf("%s", err)
	}
	out, err := json.MarshalIndent(configs, "", "  ")
	if err != nil {
		fatalf("%s", err)
	}
	fmt.Println(string(out))
}

func read(path string) configdiff.Configs {
	contents, err := os.ReadFile(path)
	if err != nil {
		fatalf("%s", err)
	}
	var configs configdiff.Configs
	if err := json.Unmarshal(contents, &configs); err != nil {
		fatalf("cannot parse %s: %s", path, err)
	}
	return configs
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
