// The public CLI replaces the generated sandbox group with hand-written commands.
// These SDK comparisons need the generated group and its normal root hooks.
package main

import (
	"context"
	"os"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/cmd/version"
	"github.com/databricks/cli/cmd/workspace/sandbox"
)

func main() {
	ctx := context.Background()
	cli := root.NewTree(ctx)
	spec := sandbox.Spec
	spec.GroupID = ""
	cli.Add(spec, version.Spec)
	if err := cli.Execute(ctx, os.Args[1:]); err != nil {
		os.Exit(root.ExitStatus(err))
	}
}
