package mutator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

type loadDBAlertFiles struct{}

func LoadDBAlertFiles() bundle.Mutator {
	return &loadDBAlertFiles{}
}

func (m *loadDBAlertFiles) Name() string {
	return "LoadDBAlertFiles"
}

type AlertFile struct {
	sql.AlertV2

	// query_text and custom_description can be split into lines to make it easier to view the diff
	// in a Git editor.
	QueryLines             []string `json:"query_lines,omitempty"`
	CustomDescriptionLines []string `json:"custom_description_lines,omitempty"`
}

func (d *AlertFile) UnmarshalJSON(data []byte) error {
	return marshal.Unmarshal(data, d)
}

func (d AlertFile) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(d)
}

func (m *loadDBAlertFiles) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Fields that are only settable in the API, and are not allowed in .dbalert.json.
	// We will only allow these fields to be set in the bundle YAML when an .dbalert.json is
	// specified. This is done to only have one way to set these fields when a .dbalert.json is
	// specified.
	allowedInYAML := []string{"warehouse_id", "display_name", "file_path", "permissions", "lifecycle"}

	for alertKey, alert := range b.Config.Resources.Alerts {
		if alert.FilePath == "" {
			continue
		}

		alertPath := structpath.NewPath(nil, "resources", "alerts", alertKey)
		alertV := b.Config.View().Lookup(alertPath)

		// No other fields other than allowedInYAML should be set in the bundle YAML.
		if alertV.Kind() != structvar.KindMap {
			return diag.FromErr(fmt.Errorf("internal error: alert value is not a map, got %s", alertV.Kind()))
		}

		for k, v := range alertV.MapItems() {

			if slices.Contains(allowedInYAML, k) {
				continue
			}

			if v.Kind() == structvar.KindNil || v.Kind() == structvar.KindInvalid {
				continue
			}

			return diag.Diagnostics{
				{
					ID:        "",
					Severity:  diag.Error,
					Summary:   fmt.Sprintf("field %s is not allowed in the bundle configuration.", k),
					Detail:    "When a .dbalert.json is specified, only the following fields are allowed in the bundle configuration: " + strings.Join(allowedInYAML, ", "),
					Paths:     []*structpath.PathNode{structpath.NewStringKey(alertPath, k)},
					Locations: v.Locations(),
				},
			}
		}

		// NormalizePaths rewrote file_path to be relative to the bundle root, but the
		// process working directory can be any directory within the bundle, so anchor
		// the read to the bundle root. Absolute paths are kept as-is by NormalizePaths.
		filePath := alert.FilePath
		if !filepath.IsAbs(filePath) {
			filePath = filepath.Join(b.BundleRootPath, filePath)
		}

		content, err := os.ReadFile(filePath)
		if err != nil {
			return diag.Diagnostics{
				{
					ID:        diag.ID(""),
					Severity:  diag.Error,
					Summary:   fmt.Sprintf("failed to read .dbalert.json file %s: %s", alert.FilePath, err),
					Detail:    "",
					Paths:     []*structpath.PathNode{structpath.NewStringKey(alertPath, "file_path")},
					Locations: alertV.Get("file_path").Locations(),
				},
			}
		}

		var dbalertFromFile AlertFile
		err = json.Unmarshal(content, &dbalertFromFile)
		if err != nil {
			return diag.Diagnostics{
				{
					ID:        diag.ID(""),
					Severity:  diag.Error,
					Summary:   fmt.Sprintf("failed to parse .dbalert.json file %s: %s", alert.FilePath, err),
					Detail:    "",
					Paths:     []*structpath.PathNode{structpath.NewStringKey(alertPath, "file_path")},
					Locations: alertV.Get("file_path").Locations(),
				},
			}
		}

		// Check that the file does not have any variable interpolations.
		if structvar.ContainsVariableReference(string(content)) {
			return diag.Diagnostics{
				{
					ID:        diag.ID(""),
					Severity:  diag.Error,
					Summary:   fmt.Sprintf(".alert file %s must not contain variable interpolations.", alert.FilePath),
					Detail:    "Please inline the alert configuration in the bundle configuration to use variables",
					Paths:     []*structpath.PathNode{structpath.NewStringKey(alertPath, "file_path")},
					Locations: alertV.Get("file_path").Locations(),
				},
			}
		}

		queryText, err := joinAlertFileLines(dbalertFromFile.QueryText, dbalertFromFile.QueryLines, "query_text", "query_lines")
		if err != nil {
			return invalidAlertFileDiag(alertKey, alert.FilePath, alertV, err)
		}

		customDescription, err := joinAlertFileLines(dbalertFromFile.CustomDescription, dbalertFromFile.CustomDescriptionLines, "custom_description", "custom_description_lines")
		if err != nil {
			return invalidAlertFileDiag(alertKey, alert.FilePath, alertV, err)
		}

		newAlert := sql.AlertV2{
			// Fields with different schema in file vs API.
			CustomDescription: customDescription,
			QueryText:         queryText,

			// API only fields. All these should be present in [allowedInYAML]
			DisplayName: alert.DisplayName,
			WarehouseId: alert.WarehouseId,

			// Fields with the same schema in file vs API.
			CustomSummary:        dbalertFromFile.CustomSummary,
			Schedule:             dbalertFromFile.Schedule,
			Evaluation:           dbalertFromFile.Evaluation,
			EffectiveRunAs:       dbalertFromFile.EffectiveRunAs,
			RunAs:                dbalertFromFile.RunAs,
			RunAsUserName:        dbalertFromFile.RunAsUserName, //nolint:staticcheck // SA1019: run_as_user_name is still accepted in alert files; run_as is the replacement
			ParentPath:           dbalertFromFile.ParentPath,
			Parameters:           dbalertFromFile.Parameters,
			CustomTemplateFormat: dbalertFromFile.CustomTemplateFormat,

			// Output only fields.
			CreateTime:     dbalertFromFile.CreateTime,
			OwnerUserName:  dbalertFromFile.OwnerUserName,
			UpdateTime:     dbalertFromFile.UpdateTime,
			LifecycleState: dbalertFromFile.LifecycleState,

			// Other fields.
			Id:              dbalertFromFile.Id,
			ForceSendFields: dbalertFromFile.ForceSendFields,
		}

		// write values from the file to the alert.
		b.Config.Resources.Alerts[alertKey].AlertV2 = newAlert
	}

	return nil
}

// joinAlertFileLines returns an alert file field that is set either as text or
// as lines. Each line is followed by a newline, so ["select 2"] gives
// "select 2\n" while the text "select 2" is kept as is. An empty text or an
// empty list counts as unset; setting both is an error.
func joinAlertFileLines(text string, lines []string, textField, linesField string) (string, error) {
	if len(lines) == 0 {
		return text, nil
	}
	if text != "" {
		return "", fmt.Errorf("%s and %s are both set; set only one", textField, linesField)
	}
	var sb strings.Builder
	for _, line := range lines {
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

func invalidAlertFileDiag(alertKey, filePath string, alertV structvar.View, err error) diag.Diagnostics {
	return diag.Diagnostics{
		{
			ID:        diag.ID(""),
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid .dbalert.json file %s: %s", filePath, err),
			Detail:    "",
			Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, "file_path"),
			Locations: alertV.Get("file_path").Locations(),
		},
	}
}
