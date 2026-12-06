package serving_endpoints

import (
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/spf13/cobra"
)

// The generated help for the provisioned-throughput commands only lists
// --json and scalar flags, and their request bodies have no flags at all, so
// users and agents had to guess the JSON shape or read the SDK source. The
// examples were each checked against the API; provisioned_model_units must be
// a multiple of the model's model_unit_chunk_size from
// serving-endpoints get-model-optimization-info.
//
// This file is separate from help_examples.go so it can merge independently of
// the PR that curates the non-provisioned-throughput commands.

const createPtEndpointExamples = `

  Example: serve a foundation model with provisioned throughput. provisioned_model_units
  must be a multiple of the model's chunk size, which you can find with
  "serving-endpoints get-model-optimization-info".

    databricks serving-endpoints create-provisioned-throughput-endpoint --json '{
      "name": "my-pt-endpoint",
      "config": {
        "served_entities": [{
          "entity_name": "system.ai.gpt-oss-120b",
          "entity_version": "1",
          "provisioned_model_units": 4
        }]
      }
    }'`

const updatePtEndpointConfigExamples = `

  Example: scale a provisioned-throughput endpoint up to six model units. The body
  replaces the endpoint's served entities, so send the full list.

    databricks serving-endpoints update-provisioned-throughput-endpoint-config my-pt-endpoint --json '{
      "config": {
        "served_entities": [{
          "entity_name": "system.ai.gpt-oss-120b",
          "entity_version": "1",
          "provisioned_model_units": 6
        }]
      }
    }'`

// appendPtHelp returns an override that appends text to a command's help.
func appendPtHelp[T any](text string) func(*cobra.Command, T) {
	return func(cmd *cobra.Command, _ T) {
		cmd.Long += text
	}
}

func init() {
	createProvisionedThroughputEndpointOverrides = append(
		createProvisionedThroughputEndpointOverrides,
		appendPtHelp[*serving.CreatePtEndpointRequest](createPtEndpointExamples),
	)
	updateProvisionedThroughputEndpointConfigOverrides = append(
		updateProvisionedThroughputEndpointConfigOverrides,
		appendPtHelp[*serving.UpdateProvisionedThroughputEndpointConfigRequest](
			updatePtEndpointConfigExamples,
		),
	)
}
