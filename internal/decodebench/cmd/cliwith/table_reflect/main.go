// Command table_reflect is the CLI's main with the table_reflect decoder linked in, to measure the
// binary size delta in the real binary. The decoder runs only when
// DECODEBENCH_FILE is set.
package main

import (
	"context"
	"os"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/aitools"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/decodebench/table"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	_ "github.com/databricks/cli/libs/hostmetadata"
	"go.yaml.in/yaml/v4"
)

func main() {
	if os.Getenv("DECODEBENCH_FILE") != "" {
		data, _ := os.ReadFile(os.Getenv("DECODEBENCH_FILE"))
		var doc yaml.Node
		_ = yaml.Unmarshal(data, &doc)
		var root config.Root
		n := 0
		res := table.DecodeReflect("databricks.yml", &doc, &root)
		n = len(res.Entries)
		_ = n
	}
	autoinstall.Run = aitools.AutoInstall
	autoinstall.InstallsFor = aitools.AutoInstallsFor
	autoinstall.AskAtLogin = aitools.AskAtLogin
	ctx := context.Background()
	err := cmd.New(ctx).Execute(ctx, os.Args[1:])
	if err != nil {
		os.Exit(root.ExitStatus(err))
	}
}
