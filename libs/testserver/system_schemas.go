package testserver

import "github.com/databricks/databricks-sdk-go/service/catalog"

// builtinSystemSchemas are the system schemas every metastore lists. Their states never
// change, since the test server doesn't model enable and disable.
var builtinSystemSchemas = []catalog.SystemSchemaInfo{
	{Schema: "access", State: "ENABLE_COMPLETED"},
	{Schema: "billing", State: "ENABLE_COMPLETED"},
	{Schema: "compute", State: "AVAILABLE"},
}

func (s *FakeWorkspace) SystemSchemasList(req Request) Response {
	page, nextPageToken, invalid := pageUCItems(req, builtinSystemSchemas)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListSystemSchemasResponse{Schemas: page, NextPageToken: nextPageToken}}
}
