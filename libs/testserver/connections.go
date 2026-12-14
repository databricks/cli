package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// ConnectionsCreate stores the connection under its full name, which UC qualifies with
// the parent schema of a schema-level connection, as in main.default.conn, and which it
// matches case-insensitively.
func (s *FakeWorkspace) ConnectionsCreate(req Request) Response {
	defer s.LockUnlock()()

	var createRequest catalog.CreateConnection
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// UC never returns a connection's credentials, which the CLI sends among its options.
	options := maps.Clone(createRequest.Options)
	delete(options, "user")
	delete(options, "password")
	delete(options, "bearer_token")

	fullName := createRequest.Name
	if createRequest.Parent != "" {
		fullName = strings.TrimPrefix(createRequest.Parent, "schemas/") + "." + createRequest.Name
	}
	if _, exists := s.Connections[strings.ToLower(fullName)]; exists {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "RESOURCE_ALREADY_EXISTS",
				"message":    fmt.Sprintf("Connection '%s' already exists", fullName),
			},
		}
	}

	connection := catalog.ConnectionInfo{
		Name:           createRequest.Name,
		FullName:       fullName,
		ConnectionType: createRequest.ConnectionType,
		Options:        options,
		Comment:        createRequest.Comment,
		Properties:     createRequest.Properties,
		// UC makes every connection read-only and ignores the value of the request.
		ReadOnly:     true,
		ConnectionId: nextUUID(),
		MetastoreId:  TestMetastore.MetastoreId,
		Owner:        s.CurrentUser().UserName,
		CreatedAt:    nowMilli(),
		CreatedBy:    s.CurrentUser().UserName,
		UpdatedBy:    s.CurrentUser().UserName,
	}
	connection.UpdatedAt = connection.CreatedAt

	s.Connections[strings.ToLower(fullName)] = connection
	return Response{Body: connection}
}

// ConnectionsList lists the connections of the schema that the request's parent names,
// such as schemas/main.default, or every connection when it names none, since parent is
// a filter.
func (s *FakeWorkspace) ConnectionsList(req Request) Response {
	defer s.LockUnlock()()

	parent := req.URL.Query().Get("parent")
	schemaPrefix := strings.ToLower(strings.TrimPrefix(parent, "schemas/")) + "."
	var connections []catalog.ConnectionInfo
	for _, key := range slices.Sorted(maps.Keys(s.Connections)) {
		if parent == "" || strings.HasPrefix(key, schemaPrefix) {
			connections = append(connections, s.Connections[key])
		}
	}
	page, nextPageToken, invalid := pageUCItems(req, connections)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListConnectionsResponse{Connections: page, NextPageToken: nextPageToken}}
}

// moveConnections moves the schema-level connections whose full name starts with
// oldPrefix, such as "main." for a catalog or "main.default." for a schema, to newPrefix.
// A metastore-level connection's name holds no period, so it never matches. The caller
// must hold the lock.
func (s *FakeWorkspace) moveConnections(oldPrefix, newPrefix string) {
	for key, connection := range s.Connections {
		if !strings.HasPrefix(key, strings.ToLower(oldPrefix)) {
			continue
		}
		delete(s.Connections, key)
		connection.FullName = newPrefix + connection.FullName[len(oldPrefix):]
		s.Connections[strings.ToLower(connection.FullName)] = connection
	}
}

// deleteConnections deletes the schema-level connections whose full name starts with
// prefix, as moveConnections matches them. The caller must hold the lock.
func (s *FakeWorkspace) deleteConnections(prefix string) {
	for key := range s.Connections {
		if strings.HasPrefix(key, strings.ToLower(prefix)) {
			delete(s.Connections, key)
		}
	}
}
