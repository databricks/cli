package resourcemutator

import (
	"context"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
)

type zeroOpsAgentFixups struct{}

func ZeroOpsAgentFixups() bundle.Mutator {
	return &zeroOpsAgentFixups{}
}

func (*zeroOpsAgentFixups) Name() string {
	return "ZeroOpsAgentFixups"
}

func (*zeroOpsAgentFixups) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	for _, agent := range b.Config.Resources.ZeroOpsAgents {
		agent.DisplayName = strings.TrimSpace(agent.DisplayName)
		if agent.Scope == nil {
			continue
		}
		for _, selector := range agent.Scope.Include {
			if tag := selector.Tag; tag != nil {
				tag.Key = strings.TrimSpace(tag.Key)
				tag.Value = strings.TrimSpace(tag.Value)
			}
		}
	}
	return nil
}
