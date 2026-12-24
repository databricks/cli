package testserver_test

import (
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
)

func TestMissingComputePolicy(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	const id = "00000000-0000-4000-8000-000000000000"
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		status, body := sendTestRequest(t, server, method, "/api/2.0/policies/compute/"+id, nil)
		assert.Equal(t, http.StatusNotFound, status, method)
		assert.JSONEq(t, `{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message": "Compute policy `+id+` does not exist"
		}`, string(body), method)
	}
}
