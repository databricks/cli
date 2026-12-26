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
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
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

	// Fields the bundle sets on an alert after its file is loaded: the default
	// parent_path and the bundle's run_as.
	setAfterLoad := []string{"parent_path", "run_as"}

alerts:
	for alertKey, alert := range b.Config.Resources.Alerts {
		if alert.FilePath == "" {
			continue
		}

		alertPath := dyn.NewPath(dyn.Key("resources"), dyn.Key("alerts"), dyn.Key(alertKey))
		alertV, err := dyn.GetByPath(b.Config.Value(), alertPath)
		if err != nil {
			return diag.FromErr(err)
		}

		// No other fields other than allowedInYAML should be set in the bundle YAML.
		m, ok := alertV.AsMap()
		if !ok {
			return diag.FromErr(fmt.Errorf("internal error: alert value is not a map, got %s", alertV.Kind()))
		}

		loaded, wasLoaded := b.ResourceFileLoaded(alertPath.String())
		for _, p := range m.Pairs() {
			k := p.Key.MustString()
			v := p.Value

			if slices.Contains(allowedInYAML, k) {
				continue
			}

			// The bundle sets these after the load, so they don't make a loaded
			// alert keep its old content; a new load keeps them (see below).
			if wasLoaded && slices.Contains(setAfterLoad, k) {
				continue
			}

			if v.Kind() == dyn.KindNil || v.Kind() == dyn.KindInvalid {
				continue
			}

			// A Python mutator updated this alert after an earlier pass loaded it:
			// keep the fields loaded from the file and the mutator's changes to them.
			// Alerts with all these fields unset are loaded again, as on the first pass.
			if wasLoaded {
				if loaded == alert.FilePath {
					continue alerts
				}
				return diag.Diagnostics{{
					ID:        diag.ID(""),
					Severity:  diag.Error,
					Summary:   FilePathChangedSummary(loaded, alert.FilePath, "the fields loaded from it, such as "+k),
					Detail:    "",
					Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, "file_path"),
					Locations: alertV.Get("file_path").Locations(),
					Err:       nil,
				}}
			}

			return diag.Diagnostics{
				{
					ID:        "",
					Severity:  diag.Error,
					Summary:   fmt.Sprintf("field %s is not allowed in the bundle configuration.", k),
					Detail:    "When a .dbalert.json is specified, only the following fields are allowed in the bundle configuration: " + strings.Join(allowedInYAML, ", "),
					Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, k),
					Locations: v.Locations(),
					Err:       nil,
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
					Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, "file_path"),
					Locations: alertV.Get("file_path").Locations(),
					// A file that can't be read is a file system error, not a configuration that does not validate.
					Err: err,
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
					Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, "file_path"),
					Locations: alertV.Get("file_path").Locations(),
					Err:       nil,
				},
			}
		}

		// Check that the file does not have any variable interpolations.
		if dynvar.ContainsVariableReference(string(content)) {
			return diag.Diagnostics{
				{
					ID:        diag.ID(""),
					Severity:  diag.Error,
					Summary:   fmt.Sprintf(".alert file %s must not contain variable interpolations.", alert.FilePath),
					Detail:    "Please inline the alert configuration in the bundle configuration to use variables",
					Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, "file_path"),
					Locations: alertV.Get("file_path").Locations(),
					Err:       nil,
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

		// Keep the parent_path and run_as the bundle set after an earlier load, unless
		// the file sets them. On the first load these are unset: the check above rejects
		// them in the YAML. After a switch to another file, values the old file set are
		// kept too, as nothing records where they came from.
		if newAlert.ParentPath == "" {
			newAlert.ParentPath = alert.ParentPath
		}
		if newAlert.RunAs == nil {
			newAlert.RunAs = alert.RunAs
		}
		// The schedule comes from the file. A load after a Python mutator, of a file loaded
		// before or of an alert the mutator moved to a file, runs after ApplyPresets, so
		// apply the pause preset here. On the first load, ApplyPresets keeps the status.
		ApplyAlertTriggerPauseStatus(&newAlert, b.Config.Presets.TriggerPauseStatus)

		// write values from the file to the alert.
		b.Config.Resources.Alerts[alertKey].AlertV2 = newAlert
		b.MarkResourceFileLoaded(alertPath.String(), alert.FilePath)
	}

	return nil
}

// ApplyAlertTriggerPauseStatus sets the pause status of the alert's schedule from
// presets.trigger_pause_status, unless the alert has no schedule or sets it already.
func ApplyAlertTriggerPauseStatus(a *sql.AlertV2, triggerPauseStatus string) {
	if triggerPauseStatus == "" || a.Schedule.QuartzCronSchedule == "" || a.Schedule.PauseStatus != "" {
		return
	}
	a.Schedule.PauseStatus = sql.SchedulePauseStatusPaused
	if triggerPauseStatus == config.Unpaused {
		a.Schedule.PauseStatus = sql.SchedulePauseStatusUnpaused
	}
}

// FilePathChangedSummary is the error for a file_path that a Python mutator
// changed while keeping content loaded from the old file: that content may be
// the old file's or the mutator's own, so the CLI doesn't pick one.
func FilePathChangedSummary(loaded, filePath, unset string) string {
	return fmt.Sprintf("file_path changed from %s to %s after the content was loaded; to load the new file, also unset %s", loaded, filePath, unset)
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

func invalidAlertFileDiag(alertKey, filePath string, alertV dyn.Value, err error) diag.Diagnostics {
	return diag.Diagnostics{
		{
			ID:        diag.ID(""),
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid .dbalert.json file %s: %s", filePath, err),
			Detail:    "",
			Paths:     structpath.NewPathSlice("resources", "alerts", alertKey, "file_path"),
			Locations: alertV.Get("file_path").Locations(),
			Err:       nil,
		},
	}
}
