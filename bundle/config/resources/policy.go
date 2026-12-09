package resources

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// Policy is a Unity Catalog ABAC policy.
//
// It embeds the full catalog.PolicyInfo so that every policy type (row filter, column mask,
// grant, deny, service) fits the same resource without a schema change. The output-only fields
// (id, created_at, created_by, updated_at, updated_by, governed_tags) are removed from the bundle
// schema by the generator and their remote changes are ignored through policies.generated.yml.
// Bundles accept only service policies for now; see validate.Policies.
type Policy struct {
	BaseResource
	catalog.PolicyInfo        //nolint:govet // PolicyInfo.Id and our depth-0 ID field both carry json:"id"; the depth-0 field wins
	ID                 string `json:"id,omitempty" bundle:"readonly"`
}

func (p *Policy) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, p)
}

func (p Policy) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(p)
}

// PolicyID composes the bundle ID of a policy. A policy name is unique only per securable, so
// the ID carries the securable too. The format matches the Terraform provider's import ID for
// databricks_policy_info, so the same string binds an existing policy.
func PolicyID(onSecurableType, onSecurableFullname, name string) string {
	return onSecurableType + "," + onSecurableFullname + "," + name
}

func ParsePolicyID(id string) (onSecurableType, onSecurableFullname, name string, err error) {
	parts := strings.Split(id, ",")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", fmt.Errorf("invalid policy id %q (want <on_securable_type>,<on_securable_fullname>,<name>)", id)
	}
	return parts[0], parts[1], parts[2], nil
}

// GetPolicyRequestFromID builds the request addressing the policy with the given ID.
func GetPolicyRequestFromID(id string) (catalog.GetPolicyRequest, error) {
	onSecurableType, onSecurableFullname, name, err := ParsePolicyID(id)
	if err != nil {
		return catalog.GetPolicyRequest{}, err
	}
	return catalog.GetPolicyRequest{
		OnSecurableType:     onSecurableType,
		OnSecurableFullname: onSecurableFullname,
		Name:                name,
	}, nil
}

func (p *Policy) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	req, err := GetPolicyRequestFromID(id)
	if err != nil {
		return false, err
	}
	_, err = w.Policies.GetPolicy(ctx, req)
	if err != nil {
		log.Debugf(ctx, "policy %s does not exist", id)
		if apierr.IsMissing(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (*Policy) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "policy",
		PluralName:    "policies",
		SingularTitle: "Policy",
		PluralTitle:   "Policies",
	}
}

// Policies have no page of their own in the workspace UI.
func (p *Policy) InitializeURL(_ url.URL) {}

func (p *Policy) GetURL() (string, bool) {
	return "", false
}

func (p *Policy) GetName() string {
	return p.Name
}
