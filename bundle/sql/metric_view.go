package sql

import (
	"context"
	"errors"

	"github.com/databricks/cli/bundle/sql/metricview"
	"github.com/databricks/cli/libs/sqlexec"
	dbsql "github.com/databricks/databricks-sdk-go/service/sql"
)

// MetricViewSpec is the definition of a metric view. Comment is the view
// comment and Properties are its table properties, both set in the view
// header. Spec is the YAML definition, passed through with every key kept;
// column names and comments live in it, because ALTER VIEW cannot declare the
// column list that CREATE VIEW accepts.
type MetricViewSpec struct {
	Comment    string
	Properties map[string]string
	Spec       string
}

// MetricViewAlterOptions lists the metadata that AlterMetricView changes
// besides the definition. It does not change table properties, which
// SetViewProperties and UnsetViewProperties change in place without replacing
// the definition. ALTER VIEW keeps the view's comment and its columns'
// comments when the new definition omits them, so a removed comment must be
// cleared explicitly.
type MetricViewAlterOptions struct {
	// UpdateComment sets the view comment to the spec's comment, clearing it
	// when the spec has none.
	UpdateComment bool
	// ClearColumnComments lists the columns whose comments are cleared by an
	// explicit empty comment in the ALTER VIEW definition, which clears them in
	// the same statement.
	ClearColumnComments []string
}

// CreateMetricView issues CREATE VIEW ... WITH METRICS LANGUAGE YAML, which
// also sets the view's comment and table properties. It does not use OR
// REPLACE, so that it fails rather than take over an existing object with the
// same name.
func CreateMetricView(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, spec MetricViewSpec) error {
	if err := metricview.Validate(spec.Spec); err != nil {
		return err
	}
	if spec.Comment != "" {
		_, hasComment, _, err := metricview.ExtractTopLevelComment(spec.Spec)
		if err != nil {
			return err
		}
		if hasComment {
			return errors.New("CreateMetricView does not accept both MetricViewSpec.Comment and a top-level comment in spec; pass the comment in only one place")
		}
	}
	if err := ValidateProperties(spec.Properties); err != nil {
		return err
	}
	body, err := metricview.EncodeForDollarQuote(spec.Spec)
	if err != nil {
		return err
	}
	stmt := "CREATE VIEW " + quoteFullName(catalog, schema, name)
	if spec.Comment != "" {
		stmt += " COMMENT " + quoteStringLiteral(spec.Comment)
	}
	stmt += " WITH METRICS LANGUAGE YAML"
	// The backend takes the properties of a metric view after the language
	// clause.
	if len(spec.Properties) > 0 {
		stmt += " TBLPROPERTIES " + formatProperties(spec.Properties)
	}
	stmt += " AS " + body
	_, err = sqlexec.New(api, warehouseID).Execute(ctx, stmt, inViewNamespace(catalog, schema)...)
	return err
}

// AlterMetricView replaces the definition of an existing metric view in place
// with ALTER VIEW ... AS, which keeps the view's identity, grants, and table
// properties, and then sets the view comment when opts.UpdateComment is set.
// It rejects non-empty spec.Properties (use SetViewProperties and
// UnsetViewProperties instead) and rejects a top-level comment in spec.Spec
// when opts.UpdateComment is set.
func AlterMetricView(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, spec MetricViewSpec, opts MetricViewAlterOptions) error {
	if len(spec.Properties) > 0 {
		return errors.New("AlterMetricView does not change table properties; use SetViewProperties and UnsetViewProperties")
	}
	if !opts.UpdateComment && spec.Comment != "" {
		return errors.New("AlterMetricView ignores MetricViewSpec.Comment unless UpdateComment is set")
	}
	if err := metricview.Validate(spec.Spec); err != nil {
		return err
	}
	if opts.UpdateComment {
		_, hasComment, _, err := metricview.ExtractTopLevelComment(spec.Spec)
		if err != nil {
			return err
		}
		if hasComment {
			return errors.New("AlterMetricView with UpdateComment does not accept a top-level comment in spec; pass the comment in MetricViewSpec.Comment instead")
		}
	}
	definition, err := metricview.WithEmptyColumnComments(spec.Spec, opts.ClearColumnComments)
	if err != nil {
		return err
	}
	body, err := metricview.EncodeForDollarQuote(definition)
	if err != nil {
		return err
	}
	// ALTER VIEW rejects the WITH METRICS LANGUAGE YAML clause that CREATE
	// VIEW requires.
	stmt := "ALTER VIEW " + quoteFullName(catalog, schema, name) + " AS " + body
	if _, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt, inViewNamespace(catalog, schema)...); err != nil {
		return err
	}
	if opts.UpdateComment {
		return SetViewComment(ctx, api, warehouseID, catalog, schema, name, spec.Comment)
	}
	return nil
}
