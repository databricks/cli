package resources

import (
	"context"
	"net/url"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

// ZeroOpsAgentNamePrefix is the prefix in the resource name agents/{zero_ops_agent_id}.
const ZeroOpsAgentNamePrefix = "agents/"

// ZeroOpsAgentConfig contains the agent settings declared in the bundle.
type ZeroOpsAgentConfig struct {
	zeroops.ZeroOpsAgent

	// The SDK takes this as a query parameter on create.
	ZeroOpsAgentId string `json:"zero_ops_agent_id,omitempty"`

	// The notification subscription is managed through a separate API.
	Notifications []zeroops.EventSubscription `json:"notifications,omitempty"`
}

func (a *ZeroOpsAgentConfig) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, a)
}

func (a ZeroOpsAgentConfig) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(a)
}

// ZeroOpsAgent is a Genie ZeroOps Agent declared under resources.zero_ops_agents.
type ZeroOpsAgent struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`
	ZeroOpsAgentConfig

	Permissions []ZeroOpsAgentPermission `json:"permissions,omitempty"`
}

func (a *ZeroOpsAgent) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, a)
}

func (a ZeroOpsAgent) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(a)
}

func (*ZeroOpsAgent) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	_, err := w.ZeroOps.GetZeroOpsAgent(ctx, zeroops.GetZeroOpsAgentRequest{
		Name: ZeroOpsAgentNamePrefix + id,
	})
	if err != nil {
		if apierr.IsMissing(err) {
			log.Debugf(ctx, "ZeroOps agent %s does not exist", id)
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (*ZeroOpsAgent) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "zero_ops_agent",
		PluralName:    "zero_ops_agents",
		SingularTitle: "ZeroOps Agent",
		PluralTitle:   "ZeroOps Agents",
	}
}

// The workspace UI has no direct agent link that works in every layout.
func (*ZeroOpsAgent) GetURL() (string, bool) {
	return "", false
}

func (*ZeroOpsAgent) InitializeURL(_ url.URL) {}

func (a *ZeroOpsAgent) GetName() string {
	return a.DisplayName
}
