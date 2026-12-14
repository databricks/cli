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
		Options:        withoutCredentials(createRequest.Options),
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

// withoutCredentials drops the credentials that the CLI sends among a connection's
// options, since UC never returns them.
func withoutCredentials(options map[string]string) map[string]string {
	options = maps.Clone(options)
	delete(options, "user")
	delete(options, "password")
	delete(options, "bearer_token")
	return options
}

func connectionDoesNotExist(name string) Response {
	return ucDoesNotExist("RESOURCE_DOES_NOT_EXIST", "Connection", name)
}

// ConnectionsGet returns the connection whose full name matches name in any case.
func (s *FakeWorkspace) ConnectionsGet(name string) Response {
	defer s.LockUnlock()()

	connection, ok := s.Connections[strings.ToLower(name)]
	if !ok {
		return connectionDoesNotExist(name)
	}
	return Response{Body: connection}
}

// ConnectionsUpdate replaces the options of the connection when the request has them, and
// renames it within its parent schema, if any, on new_name.
func (s *FakeWorkspace) ConnectionsUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	key := strings.ToLower(name)
	connection, ok := s.Connections[key]
	if !ok {
		return connectionDoesNotExist(name)
	}

	fields, errResponse := parseUpdateFields(req.Body)
	if errResponse != nil {
		return *errResponse
	}
	var updateRequest catalog.UpdateConnection
	if err := json.Unmarshal(req.Body, &updateRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// The SDK always sends options, as null when the caller sets none, which keeps the
	// connection's options.
	if string(fields["options"]) == "null" {
		delete(fields, "options")
	}
	applyUpdatedFields(&connection, updateRequest, fields)
	connection.Options = withoutCredentials(connection.Options)
	if updateRequest.NewName != "" {
		fullName := strings.TrimSuffix(connection.FullName, connection.Name) + updateRequest.NewName
		if _, exists := s.Connections[strings.ToLower(fullName)]; exists && strings.ToLower(fullName) != key {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body: map[string]string{
					"error_code": "RESOURCE_ALREADY_EXISTS",
					"message":    fmt.Sprintf("Connection '%s' already exists", fullName),
				},
			}
		}
		delete(s.Connections, key)
		// A renamed connection keeps its grants.
		if grants, ok := s.Grants[grantsKey("connection", connection.FullName)]; ok {
			delete(s.Grants, grantsKey("connection", connection.FullName))
			s.Grants[grantsKey("connection", fullName)] = grants
		}
		connection.Name = updateRequest.NewName
		connection.FullName = fullName
		key = strings.ToLower(fullName)
	}
	connection.UpdatedAt = nowMilli()
	connection.UpdatedBy = s.CurrentUser().UserName

	s.Connections[key] = connection
	return Response{Body: connection}
}

func (s *FakeWorkspace) ConnectionsDelete(name string) Response {
	defer s.LockUnlock()()

	key := strings.ToLower(name)
	connection, ok := s.Connections[key]
	if !ok {
		return connectionDoesNotExist(name)
	}
	delete(s.Connections, key)
	// UC drops a connection's grants with it, so a recreated connection starts with none.
	delete(s.Grants, grantsKey("connection", connection.FullName))
	return Response{}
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
