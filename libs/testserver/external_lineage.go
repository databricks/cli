package testserver

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) externalMetadataCreate(req Request) Response {
	var item catalog.ExternalMetadata
	if err := json.Unmarshal(req.Body, &item); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	if item.Name == "" || item.SystemType == "" || item.EntityType == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"External metadata requires name, system_type and entity_type.")
	}

	defer s.LockUnlock()()
	if _, ok := s.externalMetadata[item.Name]; ok {
		return apiError(409, "ALREADY_EXISTS",
			"External metadata '"+item.Name+"' already exists.")
	}
	item.Id = s.nextUUID()
	item.MetastoreId = TestMetastore.MetastoreId
	item.CreateTime = s.nextTimestamp()
	item.UpdateTime = item.CreateTime
	item.CreatedBy = s.CurrentUser().UserName
	item.UpdatedBy = item.CreatedBy
	if item.Owner == "" {
		item.Owner = item.CreatedBy
	}
	s.externalMetadata[item.Name] = item
	return Response{Body: item}
}

func (s *FakeWorkspace) externalMetadataGet(req Request) Response {
	return MapGetUC(s, s.externalMetadata, req.Vars["name"],
		"External metadata", "RESOURCE_DOES_NOT_EXIST")
}

func (s *FakeWorkspace) externalMetadataList(req Request) Response {
	defer s.LockUnlock()()

	items := listChildren(s.externalMetadata, "")
	page, next, err := pageByOffset(req, items, "page_size")
	if err != nil {
		return *err
	}
	return Response{Body: catalog.ListExternalMetadataResponse{
		ExternalMetadata: page,
		NextPageToken:    next,
	}}
}

func (s *FakeWorkspace) externalMetadataDelete(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	if _, ok := s.externalMetadata[name]; !ok {
		return ucDoesNotExist("RESOURCE_DOES_NOT_EXIST", "External metadata", name)
	}
	delete(s.externalMetadata, name)
	s.externalLineage = slices.DeleteFunc(s.externalLineage,
		func(edge catalog.ExternalLineageRelationship) bool {
			return lineageKey(edge.Source).metadata == name ||
				lineageKey(edge.Target).metadata == name
		})
	return Response{}
}

func (s *FakeWorkspace) externalLineageCreate(req Request) Response {
	var edge catalog.ExternalLineageRelationship
	if err := json.Unmarshal(req.Body, &edge); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	defer s.LockUnlock()()

	if edge.Source.ExternalMetadata == nil && edge.Target.ExternalMetadata == nil {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"At least one endpoint must be external metadata.")
	}
	for _, obj := range []catalog.ExternalLineageObject{edge.Source, edge.Target} {
		if lineageKey(obj) == (lineageEndpoint{}) {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Both source and target are required.")
		}
		if ref := obj.ExternalMetadata; ref != nil {
			if _, ok := s.externalMetadata[ref.Name]; !ok {
				return ucDoesNotExist("RESOURCE_DOES_NOT_EXIST",
					"External metadata", ref.Name)
			}
		}
	}
	for _, existing := range s.externalLineage {
		if lineageKey(existing.Source) == lineageKey(edge.Source) &&
			lineageKey(existing.Target) == lineageKey(edge.Target) {
			return apiError(409, "ALREADY_EXISTS", "Relationship already exists.")
		}
	}
	edge.Id = s.nextUUID()
	s.externalLineage = append(s.externalLineage, edge)
	return Response{Body: edge}
}

// Match endpoints by their identifiers, ignoring SDK bookkeeping such as
// ForceSendFields on objects decoded from the POST body.
type lineageEndpoint struct {
	metadata, table, path, model, version string
}

func lineageKey(obj catalog.ExternalLineageObject) lineageEndpoint {
	var key lineageEndpoint
	if obj.ExternalMetadata != nil {
		key.metadata = obj.ExternalMetadata.Name
	}
	if obj.Table != nil {
		key.table = obj.Table.Name
	}
	if obj.Path != nil {
		key.path = obj.Path.Url
	}
	if obj.ModelVersion != nil {
		key.model = obj.ModelVersion.Name
		key.version = obj.ModelVersion.Version
	}
	return key
}

// GET and DELETE flatten lineage objects into dotted query parameters.
func lineageObject(q url.Values, prefix string) lineageEndpoint {
	return lineageEndpoint{
		metadata: q.Get(prefix + ".external_metadata.name"),
		table:    q.Get(prefix + ".table.name"),
		path:     q.Get(prefix + ".path.url"),
		model:    q.Get(prefix + ".model_version.name"),
		version:  q.Get(prefix + ".model_version.version"),
	}
}

func (s *FakeWorkspace) externalLineageDelete(req Request) Response {
	q := req.URL.Query()
	source := lineageObject(q, "external_lineage_relationship.source")
	target := lineageObject(q, "external_lineage_relationship.target")
	if source == (lineageEndpoint{}) || target == (lineageEndpoint{}) {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Both source and target are required.")
	}

	defer s.LockUnlock()()
	for i, edge := range s.externalLineage {
		if lineageKey(edge.Source) == source && lineageKey(edge.Target) == target {
			s.externalLineage = slices.Delete(s.externalLineage, i, i+1)
			return Response{}
		}
	}
	return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Relationship does not exist.")
}

func (s *FakeWorkspace) externalLineageList(req Request) Response {
	q := req.URL.Query()
	obj := lineageObject(q, "object_info")
	direction := catalog.LineageDirection(q.Get("lineage_direction"))
	if direction != catalog.LineageDirectionDownstream &&
		direction != catalog.LineageDirectionUpstream {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"lineage_direction must be UPSTREAM or DOWNSTREAM.")
	}
	if obj == (lineageEndpoint{}) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Missing required field: object_info")
	}

	defer s.LockUnlock()()
	var items []catalog.ExternalLineageInfo
	for _, edge := range s.externalLineage {
		from, to := edge.Source, edge.Target
		if direction == catalog.LineageDirectionUpstream {
			from, to = to, from
		}
		if lineageKey(from) != obj {
			continue
		}
		info := catalog.ExternalLineageInfo{
			ExternalLineageInfo: (*catalog.ExternalLineageRelationshipInfo)(&edge),
		}
		if ref := to.ExternalMetadata; ref != nil {
			item := s.externalMetadata[ref.Name]
			info.ExternalMetadataInfo = &catalog.ExternalLineageExternalMetadataInfo{
				Name: item.Name, EntityType: item.EntityType, SystemType: item.SystemType,
			}
		}
		if to.Table != nil {
			cat, rest, _ := strings.Cut(to.Table.Name, ".")
			schema, table, _ := strings.Cut(rest, ".")
			info.TableInfo = &catalog.ExternalLineageTableInfo{
				CatalogName: cat, SchemaName: schema, Name: table,
			}
		}
		items = append(items, info)
	}
	page, next, err := pageByOffset(req, items, "page_size")
	if err != nil {
		return *err
	}
	return Response{Body: catalog.ListExternalLineageRelationshipsResponse{
		ExternalLineageRelationships: page,
		NextPageToken:                next,
	}}
}
