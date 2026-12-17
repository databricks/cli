package testserver

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/aifunctions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The CLI's --json can't set the raw JSON fields of these requests on the classic SDK, so
// no acceptance case reaches their answers.

func TestAiClassifyAnswersTheFirstLabel(t *testing.T) {
	cases := []struct {
		name   string
		labels string
	}{
		{
			name:   "array",
			labels: `["billing", "technical_support"]`,
		},
		{
			name:   "object, in the order of the document",
			labels: `{"billing": "Payments", "abuse": "Spam"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := AiClassify(Request{Body: []byte(`{"content": "Charged twice.", "labels": ` + tc.labels + `}`)})
			require.Equal(t, 0, response.StatusCode)
			body := response.Body.(aifunctions.AiClassifyResponse)
			assert.JSONEq(t, `[{"value": "billing"}]`, string(*body.Response))
			assert.Equal(t, aiFunctionsDefaultVersion, body.Metadata.Version)
		})
	}
}

func TestAiClassifyTakesOneLabelOnlyWhenMultilabel(t *testing.T) {
	response := AiClassify(Request{Body: []byte(`{"content": "x", "labels": ["billing"]}`)})
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)

	response = AiClassify(Request{Body: []byte(`{"content": "x", "labels": ["billing"], "options": {"multilabel": true}}`)})
	assert.Equal(t, 0, response.StatusCode)
}

func TestAiDecideAnswersEachQuestionAtItsLowest(t *testing.T) {
	response := AiDecide(Request{Body: []byte(`{
		"state": [{"type": "text", "text": "The mug arrived damaged."}],
		"questions": {
			"refund": {"type": "noul", "instructions": "Refund?"},
			"resolution": {"type": "choice", "instructions": "Offer?", "criteria": {"replace": "New item", "refund": "Payment"}},
			"urgency": {"type": "score", "instructions": "Urgency?", "criteria": ["Routine", "Now"]}
		},
		"options": {"version": "2.0"}
	}`)})
	require.Equal(t, 0, response.StatusCode)
	body := response.Body.(aifunctions.AiDecideResponse)
	assert.JSONEq(t, `{"answers": {
		"refund": {"type": "noul", "probability": 0},
		"resolution": {"type": "choice", "choice": "replace", "probabilities": {"replace": 1, "refund": 0}, "confidence": 1},
		"urgency": {"type": "score", "score": 0, "probabilities": {"0": 1, "1": 0}, "legend": {"0": "Routine", "1": "Now"}, "confidence": 1}
	}}`, string(*body.Response))
	assert.Equal(t, "2.0", body.Metadata.Version)
}

func TestAiDecideDefaultsToVersionOneWhichTakesAStringState(t *testing.T) {
	response := AiDecide(Request{Body: []byte(`{"state": "The mug arrived damaged.", "questions": {"refund": {"type": "noul"}}}`)})
	require.Equal(t, 0, response.StatusCode)
	assert.Equal(t, aiDecideDefaultVersion, response.Body.(aifunctions.AiDecideResponse).Metadata.Version)

	response = AiDecide(Request{Body: []byte(`{"state": "The mug arrived damaged.", "questions": {"refund": {"type": "noul"}}, "options": {"version": "2.0"}}`)})
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
}

func TestAiDecideRejectsAnUnknownQuestionType(t *testing.T) {
	response := AiDecide(Request{Body: []byte(`{"state": [{"type": "text", "text": "x"}], "questions": {"q": {"type": "guess"}}}`)})
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
}

func TestAiDecideRejectsAChoiceWhoseCriteriaAreAnArray(t *testing.T) {
	response := AiDecide(Request{Body: []byte(`{"state": "x", "questions": {"q": {"type": "choice", "criteria": ["replace", "refund"]}}}`)})
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
}

func TestAiDecideNamesTheFirstInvalidQuestionOfTheDocument(t *testing.T) {
	for range 20 {
		response := AiDecide(Request{Body: []byte(`{"state": "x", "questions": {"z": {"type": "guess"}, "a": {"type": "guess"}}}`)})
		require.Equal(t, http.StatusBadRequest, response.StatusCode)
		assert.Equal(t, "question z: type must be choice, noul or score", response.Body.(map[string]string)["message"])
	}
}

func TestAiExtractFindsNoValue(t *testing.T) {
	response := AiExtract(Request{Body: []byte(`{"content": "INV-42", "schema": {"total": {"type": "number"}, "vendor": {"type": "string"}}}`)})
	require.Equal(t, 0, response.StatusCode)
	body := response.Body.(aifunctions.AiExtractResponse)
	assert.JSONEq(t, `{"total": null, "vendor": null}`, string(*body.Response))
}
