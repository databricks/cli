package template

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/git"
)

type Template struct {
	Reader Reader
	Writer Writer

	name        TemplateName
	description string
	aliases     []string
	hidden      bool
}

type TemplateName string

const (
	AirBasic                  TemplateName = "air-basic"
	DefaultPython             TemplateName = "default-python"
	DefaultMinimal            TemplateName = "default-minimal"
	DefaultScala              TemplateName = "default-scala"
	ExperimentalDefaultPython TemplateName = "experimental-default-python-vnext"
	DefaultSql                TemplateName = "default-sql"
	LakeflowPipelines         TemplateName = "lakeflow-pipelines"
	LakeflowIntegrations      TemplateName = "lakeflow-integrations"
	// CLIPipelines is deprecated. Use LakeflowPipelines instead
	CLIPipelines TemplateName = "cli-pipelines"
	DbtSql       TemplateName = "dbt-sql"
	MlopsStacks  TemplateName = "mlops-stacks"
	Pydabs       TemplateName = "pydabs"
	AppKitApp    TemplateName = "app-appkit"
	Custom       TemplateName = "custom"
	Default      TemplateName = "default"
)

const appKitDescription = "Databricks App with AppKit (TypeScript)"

var databricksTemplates = []Template{
	// Keep this copy in sync with ai-runtime-cookbook/getting-started/air-cli;
	// two README links are absolute so they work outside the cookbook.
	{
		name:        AirBasic,
		hidden:      true,
		description: "A starter AI Runtime workload",
		Reader:      &builtinReader{name: string(AirBasic)},
		Writer:      &writerWithFullTelemetry{name: AirBasic},
	},
	{
		name:        DefaultPython,
		description: "The default Python template for Notebooks and Lakeflow",
		Reader:      &builtinReader{name: string(DefaultPython)},
		Writer:      &writerWithFullTelemetry{name: DefaultPython},
	},
	{
		name:        DefaultSql,
		description: "The default SQL template for .sql files that run with Databricks SQL",
		Reader:      &builtinReader{name: string(DefaultSql)},
		Writer:      &writerWithFullTelemetry{name: DefaultSql},
	},
	{
		name:        DefaultMinimal,
		description: "The minimal template, for advanced users",
		aliases:     []string{"empty"},
		Reader:      &builtinReader{name: string(DefaultMinimal)},
		Writer:      &writerWithFullTelemetry{name: DefaultMinimal},
	},
	{
		name:        DefaultScala,
		description: "The default Scala template for JAR jobs",
		Reader:      &builtinReader{name: string(DefaultScala)},
		Writer:      &writerWithFullTelemetry{name: DefaultScala},
	},
	{
		name:        LakeflowPipelines,
		hidden:      true,
		description: "The default template for Lakeflow Spark Declarative Pipelines",
		Reader:      &builtinReader{name: string(LakeflowPipelines)},
		Writer:      &writerWithFullTelemetry{name: LakeflowPipelines},
	},
	{
		name:        LakeflowIntegrations,
		description: "The template for Lakeflow integrations",
		Reader:      &builtinReader{name: string(LakeflowIntegrations)},
		Writer:      &writerWithFullTelemetry{name: LakeflowIntegrations},
	},
	{
		name:        CLIPipelines,
		hidden:      true,
		description: "The default template for CLI pipelines",
		Reader:      &builtinReader{name: string(LakeflowPipelines)},
		Writer:      &writerWithFullTelemetry{name: CLIPipelines},
	},
	{
		name:        DbtSql,
		description: "The dbt SQL template (databricks.com/blog/delivering-cost-effective-data-real-time-dbt-and-databricks)",
		Reader:      &builtinReader{name: string(DbtSql)},
		Writer:      &writerWithFullTelemetry{name: DbtSql},
	},
	{
		name:        MlopsStacks,
		description: "The Databricks MLOps Stacks template (github.com/databricks/mlops-stacks)",
		aliases:     []string{"mlops-stack"},
		Reader:      &gitReader{gitUrl: "https://github.com/databricks/mlops-stacks", cloneFunc: git.Clone},
		Writer:      &writerWithFullTelemetry{name: MlopsStacks},
	},
	{
		name:        Pydabs,
		hidden:      false,
		description: "A variant of the 'default-python' template that defines resources in Python instead of YAML",
		Reader:      &builtinReader{name: string(Pydabs)},
		Writer:      &writerWithFullTelemetry{name: Pydabs},
	},
}

func HelpDescriptions() string {
	var lines []string
	for _, template := range databricksTemplates {
		if template.name != Custom && !template.hidden {
			lines = append(lines, fmt.Sprintf("- %s: %s", template.name, template.description))
		}
	}
	lines = append(lines, fmt.Sprintf("- %s: %s", AppKitApp, appKitDescription))
	return strings.Join(lines, "\n")
}

var customTemplateDescription = "Bring your own template"

func options() []cmdio.Tuple {
	names := make([]cmdio.Tuple, 0, len(databricksTemplates))
	for _, template := range databricksTemplates {
		if template.hidden {
			continue
		}
		tuple := cmdio.Tuple{
			Name: string(template.name),
			Id:   template.description,
		}
		names = append(names, tuple)
	}
	names = append(names, cmdio.Tuple{Name: string(AppKitApp), Id: appKitDescription})

	names = append(names, cmdio.Tuple{
		Name: "custom...",
		Id:   customTemplateDescription,
	})
	return names
}

func SelectTemplate(ctx context.Context) (TemplateName, error) {
	if !cmdio.IsPromptSupported(ctx) {
		return "", errors.New("prompting is not supported. Please specify the path, name or URL of the template to use")
	}
	description, err := cmdio.SelectOrdered(ctx, options(), "Template to use")
	if err != nil {
		return "", err
	}

	if description == customTemplateDescription {
		return TemplateName(""), ErrCustomSelected
	}
	if description == appKitDescription {
		return AppKitApp, nil
	}

	for _, template := range databricksTemplates {
		if template.description == description {
			return template.name, nil
		}
	}

	return "", fmt.Errorf("template with description %s not found", description)
}

func GetDatabricksTemplate(name TemplateName) *Template {
	for _, template := range databricksTemplates {
		if template.name == name || slices.Contains(template.aliases, string(name)) {
			return &template
		}
	}

	return nil
}
