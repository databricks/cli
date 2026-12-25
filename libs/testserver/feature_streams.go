package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func (s *FakeWorkspace) KafkaConfigsCreate(req Request) Response {
	var config ml.KafkaConfig
	if err := json.Unmarshal(req.Body, &config); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if config.KeySchema == nil && config.ValueSchema == nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"At least one of key_schema and value_schema is required.")
	}

	defer s.LockUnlock()()

	if _, ok := s.KafkaConfigs[config.Name]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Kafka config "+config.Name+" already exists.")
	}
	s.KafkaConfigs[config.Name] = config
	return Response{Body: config}
}

func (s *FakeWorkspace) KafkaConfigsList(req Request) Response {
	defer s.LockUnlock()()

	configs := listChildren(s.KafkaConfigs, "")
	page, token, invalid := pageByOffset(req, configs, "page_size")
	if invalid != nil {
		return *invalid
	}
	// Only individual configs include schemas.
	for i := range page {
		page[i].KeySchema = nil
		page[i].ValueSchema = nil
	}
	return Response{Body: ml.ListKafkaConfigsResponse{
		KafkaConfigs:  page,
		NextPageToken: token,
	}}
}

func (s *FakeWorkspace) StreamsCreate(req Request) Response {
	var stream ml.Stream
	if err := json.Unmarshal(req.Body, &stream); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}

	defer s.LockUnlock()()

	if _, ok := s.Streams[stream.Name]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Stream "+stream.Name+" already exists.")
	}
	stream.CreateTime = nowTime(s)
	stream.CreatedBy = s.CurrentUser().UserName
	s.Streams[stream.Name] = stream
	return Response{Body: stream}
}

func (s *FakeWorkspace) StreamsList(req Request) Response {
	defer s.LockUnlock()()

	prefix := req.URL.Query().Get("parent")
	if prefix != "" {
		prefix += "."
	}
	streams := listChildren(s.Streams, prefix)
	page, token, invalid := pageByOffset(req, streams, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.ListStreamsResponse{
		Streams:       page,
		NextPageToken: token,
	}}
}
