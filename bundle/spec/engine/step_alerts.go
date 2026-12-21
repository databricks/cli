package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

// alertFile is the definition of an alert in a .dbalert.json file: an alert of the API, whose two
// long texts may be written as lines (Go load_dbalert_files.go AlertFile).
type alertFile struct {
	sql.AlertV2

	QueryLines             []string `json:"query_lines,omitempty"`
	CustomDescriptionLines []string `json:"custom_description_lines,omitempty"`
}

func (d *alertFile) UnmarshalJSON(data []byte) error {
	return marshal.Unmarshal(data, d)
}

func (d alertFile) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(d)
}

// alertInYAML are the fields a bundle may write next to file_path.
var alertInYAML = []int{fAlert_WarehouseId, fAlert_DisplayName, fAlert_FilePath, fAlert_Permissions, fAlert_Lifecycle}

// stepAlertFiles gives an alert that names a .dbalert.json file the definition of that file. The
// fields of the file replace those of the bundle, which may write only the ones of alertInYAML
// beside the path. A file that cannot be read or holds a reference gives nothing: the rules of
// file_path report it.
//
//spec:claims alerts.*#fill#1
//spec:claims alerts.*.*#check#1
//spec:reads resources.alerts.*.file_path
//spec:writes resources.alerts.*
//spec:before resources.alerts.*.parent_path resources.alerts.*.schedule.pause_status
func (s *state) stepAlertFiles() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(s.cfg.Resources.Alerts)) {
		a, m := s.cfg.Resources.Alerts[key], rm.AlertsMeta[key]
		if a == nil || m == nil || a.FilePath == "" {
			continue
		}
		if s.alertFieldNotAllowed(key, m) {
			return
		}
		path := a.FilePath
		if !filepath.IsAbs(path) {
			path = filepath.Join(s.dir, path)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var file alertFile
		if json.Unmarshal(content, &file) != nil || len(rt.RefMatches(string(content))) > 0 {
			continue
		}
		if len(file.QueryLines) > 0 && file.QueryText != "" || len(file.CustomDescriptionLines) > 0 && file.CustomDescription != "" {
			continue
		}
		a.AlertV2 = sql.AlertV2{
			CustomDescription: joinedLines(file.CustomDescription, file.CustomDescriptionLines),
			QueryText:         joinedLines(file.QueryText, file.QueryLines),

			DisplayName: a.DisplayName,
			WarehouseId: a.WarehouseId,

			CustomSummary:        file.CustomSummary,
			Schedule:             file.Schedule,
			Evaluation:           file.Evaluation,
			EffectiveRunAs:       file.EffectiveRunAs,
			RunAs:                file.RunAs,
			RunAsUserName:        file.RunAsUserName, //nolint:staticcheck // SA1019: run_as_user_name is still accepted in alert files
			ParentPath:           file.ParentPath,
			Parameters:           file.Parameters,
			CustomTemplateFormat: file.CustomTemplateFormat,

			CreateTime:     file.CreateTime,
			OwnerUserName:  file.OwnerUserName,
			UpdateTime:     file.UpdateTime,
			LifecycleState: file.LifecycleState,

			Id:              file.Id,
			ForceSendFields: file.ForceSendFields,
		}
		// The fields of the file are written by this rule; the ones the bundle wrote keep their place.
		was := *m
		fromFile := resources.Alert{AlertV2: a.AlertV2}
		*m = AlertMeta{}
		markWritten(s.meta, &fromFile, m)
		m.Self = was.Self
		for _, f := range alertInYAML {
			if was.F[f].Pres() != Absent {
				m.F[f] = was.F[f]
			}
		}
		m.PermissionsMeta, m.LifecycleMeta = was.PermissionsMeta, was.LifecycleMeta
		// The two fields the bundle may write take only their names from the file: a field the file
		// has and the bundle does not is written empty (alert_from_file).
		var keys map[string]json.RawMessage
		_ = json.Unmarshal(content, &keys)
		for name, f := range map[string]int{"display_name": fAlert_DisplayName, "warehouse_id": fAlert_WarehouseId} {
			if v, ok := keys[name]; ok && string(v) != "null" && m.F[f].Pres() == Absent {
				m.F[f].wrote(s.meta)
			}
		}
		s.ver[fRoot_Resources]++
	}
}

// alertFieldNotAllowed reports the first field of an alert with a file that the bundle may not
// write, in the order of the file, and whether there is one.
func (s *state) alertFieldNotAllowed(key string, m *AlertMeta) bool {
	at := -1
	for f := range m.F {
		if slices.Contains(alertInYAML, f) || m.F[f].Pres() != Set || m.F[f].Pos(s.meta).Line == 0 {
			continue
		}
		if at < 0 || before(m.F[f].Pos(s.meta), m.F[at].Pos(s.meta)) {
			at = f
		}
	}
	if at < 0 {
		return false
	}
	st, _ := reflStructs.Load(reflect.TypeFor[resources.Alert]())
	name := st.(*reflStruct).fields[at].name
	s.report(stepRule("alerts.*.*#check#1"), diag.Error, fmt.Sprintf("field %s is not allowed in the bundle configuration.", name),
		Pos{}, "resources", "alerts", key, name)
	return true
}

// before reports whether a place is earlier than another one in the files.
func before(a, b Pos) bool {
	if a.File != b.File {
		return a.File < b.File
	}
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.Col < b.Col
}

// joinedLines is a text of an alert file that is written either as text or as lines, each line
// followed by a newline.
func joinedLines(text string, lines []string) string {
	if len(lines) == 0 {
		return text
	}
	var sb strings.Builder
	for _, line := range lines {
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	return sb.String()
}
