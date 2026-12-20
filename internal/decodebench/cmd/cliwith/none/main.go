// Command none is the CLI's main with the none decoder linked in, to measure the
// binary size delta in the real binary. The decoder runs only when
// DECODEBENCH_FILE is set.
package main

import (
	"context"
	"os"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/aitools"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	_ "github.com/databricks/cli/libs/hostmetadata"
)

func main() {

	autoinstall.Run = aitools.AutoInstall
	autoinstall.InstallsFor = aitools.AutoInstallsFor
	autoinstall.AskAtLogin = aitools.AskAtLogin
	ctx := context.Background()
	err := cmd.New(ctx).Execute(ctx, os.Args[1:])
	if err != nil {
		os.Exit(root.ExitStatus(err))
	}
}
