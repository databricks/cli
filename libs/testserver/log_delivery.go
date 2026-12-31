package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/billing"
)

// logDeliveryPageSize is small so that three configurations already take two pages. The API
// takes no page size and returns every configuration on one page today, but it declares
// paging by page_token, which the SDKs follow.
const logDeliveryPageSize = 2

func (s *FakeWorkspace) LogDeliveryCreate(req Request, accountID string) Response {
	// Unmarshal into the stored type directly: the create parameters and the configuration
	// share JSON field names.
	var body struct {
		LogDeliveryConfiguration billing.LogDeliveryConfiguration `json:"log_delivery_configuration"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	// The fake leaves out log_delivery_status, which the API returns only behind a flag, and
	// the delivery_start_time that the API defaults to the current month.
	config := body.LogDeliveryConfiguration
	config.AccountId = accountID
	config.ConfigId = s.nextUUID()
	if config.Status == "" {
		config.Status = billing.LogDeliveryConfigStatusEnabled
	}
	config.CreationTime = req.nowMilli()
	config.UpdateTime = config.CreationTime

	defer s.LockUnlock()()

	s.LogDeliveryConfigurations["accounts/"+accountID+"/log-delivery/"+config.ConfigId] = config
	return Response{Body: billing.WrappedLogDeliveryConfiguration{LogDeliveryConfiguration: &config}}
}

func (s *FakeWorkspace) LogDeliveryList(req Request, accountID string) Response {
	query := req.URL.Query()
	credentialsID := query.Get("credentials_id")
	storageConfigurationID := query.Get("storage_configuration_id")
	status := query.Get("status")

	defer s.LockUnlock()()

	var configs []billing.LogDeliveryConfiguration
	for _, config := range listChildren(s.LogDeliveryConfigurations, "accounts/"+accountID+"/log-delivery/") {
		if (credentialsID == "" || config.CredentialsId == credentialsID) &&
			(storageConfigurationID == "" || config.StorageConfigurationId == storageConfigurationID) &&
			(status == "" || string(config.Status) == status) {
			configs = append(configs, config)
		}
	}
	page, nextPageToken, invalid := pageAtOffset(req, configs, logDeliveryPageSize)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: billing.WrappedLogDeliveryConfigurations{LogDeliveryConfigurations: page, NextPageToken: nextPageToken}}
}
