package testserver

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/aifunctions"
)

// The AI Functions fake runs no model. It answers each function with the first or lowest
// answer that the request allows, so a test can predict it, and reports the version the
// request asks for, or these defaults. ai_decide's is the deprecated version that the API
// documents as its default while callers move to 2.0; the others are the versions of the
// API's examples.
const (
	aiFunctionsDefaultVersion     = "2.1"
	aiDecideDefaultVersion        = "1.0"
	aiParseDocumentDefaultVersion = "2.0"
)

// AiClassify answers with the first label.
func AiClassify(req Request) Response {
	var request aifunctions.AiClassifyRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return aiFunctionsInvalidRequest("Invalid request body: " + err.Error())
	}
	if isJSONNull(request.Content) {
		return aiFunctionsInvalidRequest("content is required")
	}
	labels, err := jsonNames(request.Labels)
	if err != nil {
		return aiFunctionsInvalidRequest("labels must be a JSON array of strings or a JSON object")
	}
	options := valueOrZero(request.Options)
	minLabels := 2
	if options.Multilabel {
		minLabels = 1
	}
	if len(labels) < minLabels || len(labels) > 5000 {
		return aiFunctionsInvalidRequest("labels must have " + strconv.Itoa(minLabels) + " to 5000 labels")
	}

	response := mustMarshalRaw([]map[string]string{{"value": labels[0]}})
	return Response{Body: aifunctions.AiClassifyResponse{
		Response: &response,
		Metadata: &aifunctions.AiClassifyResponseMetadata{Version: cmp.Or(options.Version, aiFunctionsDefaultVersion)},
	}}
}

// aiDecideQuestion is a question of an ai_decide request.
type aiDecideQuestion struct {
	Type     string          `json:"type"`
	Criteria json.RawMessage `json:"criteria"`
}

// AiDecide answers each question at its lowest: the first option of a choice, level 0 of a
// score, and probability 0 of a noul.
func AiDecide(req Request) Response {
	var request aifunctions.AiDecideRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return aiFunctionsInvalidRequest("Invalid request body: " + err.Error())
	}
	var questions map[string]aiDecideQuestion
	if err := json.Unmarshal(request.Questions, &questions); err != nil || len(questions) == 0 {
		return aiFunctionsInvalidRequest("questions must be a nonempty JSON object")
	}
	// Check the questions in the order of the document, so the error of a request with more
	// than one invalid question names the same one each time.
	ids, err := jsonNames(request.Questions)
	if err != nil {
		return aiFunctionsInvalidRequest("questions must be a nonempty JSON object")
	}
	// Version 2.0 takes the state as an array of typed content objects; version 1.0 also
	// takes a string or an object.
	version := cmp.Or(valueOrZero(request.Options).Version, aiDecideDefaultVersion)
	var state []json.RawMessage
	if version == "2.0" && (json.Unmarshal(request.State, &state) != nil || len(state) == 0) {
		return aiFunctionsInvalidRequest("state must be a nonempty JSON array")
	}
	if isJSONNull(request.State) {
		return aiFunctionsInvalidRequest("state is required")
	}

	answers := map[string]any{}
	for _, id := range ids {
		question := questions[id]
		switch question.Type {
		case "noul":
			answers[id] = map[string]any{"type": "noul", "probability": 0}
		case "choice":
			// The criteria of a choice are an object; jsonNames also takes an array.
			var descriptions map[string]string
			options, err := jsonNames(question.Criteria)
			if json.Unmarshal(question.Criteria, &descriptions) != nil || err != nil || len(options) == 0 {
				return aiFunctionsInvalidRequest("question " + id + ": criteria of a choice must map options to descriptions")
			}
			probabilities := map[string]float64{}
			for _, option := range options {
				probabilities[option] = 0
			}
			probabilities[options[0]] = 1
			answers[id] = map[string]any{"type": "choice", "choice": options[0], "probabilities": probabilities, "confidence": 1}
		case "score":
			var levels []string
			if err := json.Unmarshal(question.Criteria, &levels); err != nil || len(levels) < 2 || len(levels) > 10 {
				return aiFunctionsInvalidRequest("question " + id + ": criteria of a score must be an array of 2 to 10 descriptions")
			}
			probabilities := map[string]float64{}
			legend := map[string]string{}
			for i, level := range levels {
				probabilities[strconv.Itoa(i)] = 0
				legend[strconv.Itoa(i)] = level
			}
			probabilities["0"] = 1
			answers[id] = map[string]any{"type": "score", "score": 0, "probabilities": probabilities, "legend": legend, "confidence": 1}
		default:
			return aiFunctionsInvalidRequest("question " + id + ": type must be choice, noul or score")
		}
	}

	response := mustMarshalRaw(map[string]any{"answers": answers})
	return Response{Body: aifunctions.AiDecideResponse{
		Response: &response,
		Metadata: &aifunctions.AiDecideResponseMetadata{Version: version},
	}}
}

// AiExtract finds no value for any field of the schema.
func AiExtract(req Request) Response {
	var request aifunctions.AiExtractRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return aiFunctionsInvalidRequest("Invalid request body: " + err.Error())
	}
	if isJSONNull(request.Content) {
		return aiFunctionsInvalidRequest("content is required")
	}
	fields, err := jsonNames(request.Schema)
	if err != nil || len(fields) == 0 || len(fields) > 256 {
		return aiFunctionsInvalidRequest("schema must be a JSON array or object of 1 to 256 fields")
	}

	values := map[string]any{}
	for _, field := range fields {
		values[field] = nil
	}
	response := mustMarshalRaw(values)
	return Response{Body: aifunctions.AiExtractResponse{
		Response: &response,
		Metadata: &aifunctions.AiExtractResponseMetadata{Version: cmp.Or(valueOrZero(request.Options).Version, aiFunctionsDefaultVersion)},
	}}
}

// AiParseDocument parses a file of a volume, or a base64 data URL, as one text element whose
// content is the document's bytes.
func (s *FakeWorkspace) AiParseDocument(req Request) Response {
	var request aifunctions.AiParseDocumentRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return aiFunctionsInvalidRequest("Invalid request body: " + err.Error())
	}

	metadata := aifunctions.AiParseDocumentResponseMetadata{
		Id:      s.nextUUID(),
		Version: cmp.Or(valueOrZero(request.Options).Version, aiParseDocumentDefaultVersion),
	}
	var data []byte
	switch {
	case strings.HasPrefix(request.Content, "/Volumes/"):
		defer s.LockUnlock()()
		entry, ok := s.files[request.Content]
		if !ok {
			return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "File "+request.Content+" does not exist")
		}
		data = entry.Data
		metadata.FileMetadata = &aifunctions.AiParseDocumentFileMetadata{
			FilePath:             request.Content,
			FileName:             path.Base(request.Content),
			FileSize:             int64(len(data)),
			FileModificationTime: entry.Modified.Format(http.TimeFormat),
		}
	case strings.HasPrefix(request.Content, "data:"):
		_, encoded, ok := strings.Cut(request.Content, ";base64,")
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || err != nil {
			return aiFunctionsInvalidRequest("content is not a valid base64 data URL")
		}
		data = decoded
	default:
		return aiFunctionsInvalidRequest("content must be a Unity Catalog volume path or a base64 data URL")
	}

	document := mustMarshalRaw(map[string]any{
		"elements": []map[string]any{{"id": 0, "type": "text", "content": string(data)}},
		"pages":    []map[string]any{{"id": 0}},
	})
	return Response{Body: aifunctions.AiParseDocumentResponse{Document: &document, Metadata: &metadata}}
}

// AiBatchCreate creates a batch, which stays pending since the fake runs none.
func (s *FakeWorkspace) AiBatchCreate(req Request) Response {
	var request aifunctions.Batch
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return aiFunctionsInvalidRequest("Invalid request body: " + err.Error())
	}
	if request.Endpoint == "" || request.InputRef == "" || request.OutputRef == "" {
		return aiFunctionsInvalidRequest("endpoint, input_ref and output_ref are required")
	}

	defer s.LockUnlock()()

	batch := aifunctions.Batch{
		Name:       "batch_" + strings.ReplaceAll(s.nextUUID(), "-", ""),
		Endpoint:   request.Endpoint,
		InputRef:   request.InputRef,
		OutputRef:  request.OutputRef,
		Params:     request.Params,
		Status:     aifunctions.BatchStatusPending,
		CreateTime: sdktime.New(time.Unix(0, s.nowNano()).UTC()),
	}
	s.AiBatches[batch.Name] = batch
	return Response{Body: batch}
}

func (s *FakeWorkspace) AiBatchGet(name string) Response {
	defer s.LockUnlock()()

	batch, ok := s.AiBatches[name]
	if !ok {
		return aiBatchNotFound(name)
	}
	return Response{Body: batch}
}

func (s *FakeWorkspace) AiBatchList(req Request) Response {
	defer s.LockUnlock()()

	names := slices.Sorted(maps.Keys(s.AiBatches))
	page, nextPageToken, invalid := pageByOffset(req, names, "page_size")
	if invalid != nil {
		return *invalid
	}
	resp := aifunctions.ListBatchesResponse{NextPageToken: nextPageToken}
	for _, name := range page {
		resp.Batches = append(resp.Batches, s.AiBatches[name])
	}
	return Response{Body: resp}
}

// AiBatchCancel cancels a batch at once, since the fake has no request in flight to wait for.
func (s *FakeWorkspace) AiBatchCancel(name string) Response {
	defer s.LockUnlock()()

	batch, ok := s.AiBatches[name]
	if !ok {
		return aiBatchNotFound(name)
	}
	batch.Status = aifunctions.BatchStatusCancelled
	s.AiBatches[name] = batch
	return Response{Body: aifunctions.CancelBatchResponse{}}
}

func aiBatchNotFound(name string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "Batch "+name+" does not exist")
}

func aiFunctionsInvalidRequest(message string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

// jsonNames returns the strings of a JSON array of strings, or the keys of a JSON object in
// the order that the document lists them.
func jsonNames(raw json.RawMessage) ([]string, error) {
	var names []string
	if err := json.Unmarshal(raw, &names); err == nil {
		return names, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("not an array of strings or an object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		names = append(names, key.(string))
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
	}
	return names, nil
}

// isJSONNull reports whether a field of raw JSON is missing or null.
func isJSONNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

func mustMarshalRaw(value any) json.RawMessage {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return raw
}

// valueOrZero returns the value that options points to, or the zero value for nil options.
func valueOrZero[T any](options *T) T {
	if options == nil {
		var zero T
		return zero
	}
	return *options
}
