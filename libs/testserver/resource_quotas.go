package testserver

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// The quotas the fake keeps, with Unity Catalog's documented limits: catalogs per metastore
// and schemas per catalog. Counts are current on every read, while the real API refreshes
// them asynchronously.
const (
	catalogQuotaName  = "catalog-quota"
	catalogQuotaLimit = 1000
	schemaQuotaName   = "schema-quota"
	schemaQuotaLimit  = 10000
)

// resourceQuotas returns every quota of the metastore: its catalog quota, then the schema
// quota of each catalog. Each quota force-sends its count, so that a count of 0 is printed
// rather than left out. Callers must hold the workspace lock.
func (s *FakeWorkspace) resourceQuotas(refreshedAt int64) []catalog.QuotaInfo {
	quotas := []catalog.QuotaInfo{{
		ParentSecurableType: catalog.SecurableTypeMetastore,
		ParentFullName:      TestMetastore.MetastoreId,
		QuotaName:           catalogQuotaName,
		QuotaCount:          len(s.Catalogs),
		QuotaLimit:          catalogQuotaLimit,
		LastRefreshedAt:     refreshedAt,
		ForceSendFields:     []string{"QuotaCount"},
	}}
	for _, name := range slices.Sorted(maps.Keys(s.Catalogs)) {
		count := 0
		for _, schema := range s.Schemas {
			if schema.CatalogName == name {
				count++
			}
		}
		quotas = append(quotas, catalog.QuotaInfo{
			ParentSecurableType: catalog.SecurableTypeCatalog,
			ParentFullName:      name,
			QuotaName:           schemaQuotaName,
			QuotaCount:          count,
			QuotaLimit:          schemaQuotaLimit,
			LastRefreshedAt:     refreshedAt,
			ForceSendFields:     []string{"QuotaCount"},
		})
	}
	return quotas
}

func (s *FakeWorkspace) ResourceQuotaGet(req Request) Response {
	defer s.LockUnlock()()

	parentType := catalog.SecurableType(strings.ToUpper(req.Vars["parent_securable_type"]))
	parentName := req.Vars["parent_full_name"]
	quotaName := req.Vars["quota_name"]
	for _, quota := range s.resourceQuotas(req.nowMilli()) {
		if quota.ParentSecurableType == parentType && quota.ParentFullName == parentName && quota.QuotaName == quotaName {
			return Response{Body: catalog.GetQuotaResponse{QuotaInfo: &quota}}
		}
	}
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Quota %s of %s '%s' does not exist.", quotaName, parentType, parentName),
		},
	}
}

func (s *FakeWorkspace) ResourceQuotaList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, errResponse := pageByOffset(req, s.resourceQuotas(req.nowMilli()), "max_results")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: catalog.ListQuotasResponse{
		Quotas:        page,
		NextPageToken: nextPageToken,
	}}
}
