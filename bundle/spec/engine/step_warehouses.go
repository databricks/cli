package engine

import (
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

// stepWarehouseTags adds the tags of the presets to every SQL warehouse, as a list of pairs with
// the key and the value normalized for the cloud (Go apply_presets.go: "SQL Warehouses: Prefix,
// Tags"). The tags block is made when there is a preset tag; a tag whose normalized key the
// warehouse already has is not added. The tags are added in key order.
//
//spec:claims resources.sql_warehouses.*.tags#default#1
//spec:claims resources.sql_warehouses.*.tags.custom_tags#fill#1
//spec:calls tag_key tag_value
//spec:reads presets.tags
//spec:writes resources.sql_warehouses.*.tags
func (s *state) stepWarehouseTags() {
	tags := s.cfg.Presets.Tags
	rm := s.root.ResourcesMeta
	if len(tags) == 0 || rm == nil || len(s.cfg.Resources.SqlWarehouses) == 0 {
		return
	}
	keys := slices.Sorted(maps.Keys(tags))
	for k, w := range s.cfg.Resources.SqlWarehouses {
		m := rm.SqlWarehousesMeta[k]
		if w == nil || m == nil {
			continue
		}
		if w.Tags == nil {
			w.Tags = &sql.EndpointTags{}
			m.F[fSqlWarehouse_Tags].wrote(s.meta)
		}
		if m.TagsMeta == nil {
			m.TagsMeta = &EndpointTagsMeta{}
		}
		for _, key := range keys {
			nk := s.fn_tag_key(rt.Some(key)).V
			if slices.ContainsFunc(w.Tags.CustomTags, func(t sql.EndpointTagPair) bool { return t.Key == nk }) {
				continue
			}
			w.Tags.CustomTags = append(w.Tags.CustomTags, sql.EndpointTagPair{Key: nk, Value: s.fn_tag_value(rt.Some(tags[key])).V})
			pair := EndpointTagPairMeta{}
			pair.F[fEndpointTagPair_Key].wrote(s.meta)
			pair.F[fEndpointTagPair_Value].wrote(s.meta)
			// the metas stay parallel to the list
			for len(m.TagsMeta.CustomTagsMeta) < len(w.Tags.CustomTags)-1 {
				m.TagsMeta.CustomTagsMeta = append(m.TagsMeta.CustomTagsMeta, EndpointTagPairMeta{})
			}
			m.TagsMeta.CustomTagsMeta = append(m.TagsMeta.CustomTagsMeta, pair)
			m.TagsMeta.F[fEndpointTags_CustomTags].wrote(s.meta)
		}
	}
	s.ver[fRoot_Resources]++
}
