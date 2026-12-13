package testserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The kinds of object Assume can make: the names lookup variables use for them, and volume.
const (
	AssumedCluster          = "cluster"
	AssumedClusterPolicy    = "cluster_policy"
	AssumedInstancePool     = "instance_pool"
	AssumedJob              = "job"
	AssumedServicePrincipal = "service_principal"

	AssumedNotificationDestination = "notification_destination"
	AssumedPipeline                = "pipeline"
	AssumedDashboard               = "dashboard"
	AssumedAlert                   = "alert"
	AssumedQuery                   = "query"
	AssumedMetastore               = "metastore"
	AssumedUsagePolicy             = "usage_policy"
	AssumedVolume                  = "volume"
	AssumedWarehouse               = "warehouse"
)

// ErrCannotAssume is returned for a kind of object Assume cannot make.
var ErrCannotAssume = errors.New("the fake cannot assume an object of this kind")

// assumable is how Assume finds and makes one kind of object.
type assumable struct {
	// find returns the ID of the objects named name. The caller holds the workspace's lock.
	find func(s *FakeWorkspace, name string) []string

	// create makes the object with the workspace's own handler, which takes the lock.
	create func(s *FakeWorkspace, name string) (any, error)
}

var assumables = map[string]assumable{
	AssumedWarehouse: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, w := range s.SqlWarehouses {
				if w.Name == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.SqlWarehousesUpsert(assumeRequest(map[string]any{
				"name":                      name,
				"cluster_size":              "2X-Small",
				"warehouse_type":            "PRO",
				"enable_serverless_compute": true,
			}), ""), nil
		},
	},
	AssumedCluster: {
		find: func(s *FakeWorkspace, name string) []string {
			// The embedded server lists the fixed clusters too (see embedded_lists.go).
			var ids []string
			for _, c := range fixedClusters {
				if c.ClusterName == name {
					ids = append(ids, c.ClusterId)
				}
			}
			for id, c := range s.Clusters {
				if c.ClusterName == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.ClustersCreate(assumeRequest(map[string]any{
				"cluster_name":  name,
				"spark_version": "15.4.x-scala2.12",
				"num_workers":   1,
			})), nil
		},
	},
	AssumedClusterPolicy: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, p := range s.ClusterPolicies {
				if p.Name == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.ClusterPoliciesCreate(assumeRequest(map[string]any{
				"name":       name,
				"definition": "{}",
			})), nil
		},
	},
	AssumedInstancePool: {
		find: func(s *FakeWorkspace, name string) []string {
			// The embedded server lists the fixed pools too (see embedded_lists.go).
			var ids []string
			for _, p := range fixedInstancePools {
				if p.InstancePoolName == name {
					ids = append(ids, p.InstancePoolId)
				}
			}
			for id, p := range s.InstancePools {
				if p.InstancePoolName == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.InstancePoolsCreate(assumeRequest(map[string]any{
				"instance_pool_name": name,
				"node_type_id":       "i3.xlarge",
			})), nil
		},
	},
	AssumedJob: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, j := range s.Jobs {
				if j.Settings != nil && j.Settings.Name == name {
					ids = append(ids, strconv.FormatInt(id, 10))
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.JobsCreate(assumeRequest(map[string]any{"name": name})), nil
		},
	},
	AssumedServicePrincipal: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for _, sp := range s.ServicePrincipals {
				if sp.DisplayName == name {
					ids = append(ids, sp.ApplicationId)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.ServicePrincipalsCreate(assumeRequest(map[string]any{
				"displayName": name,
				"active":      true,
			})), nil
		},
	},
	AssumedNotificationDestination: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, d := range s.NotificationDestinations {
				if d.DisplayName == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.NotificationDestinationsCreate(assumeRequest(map[string]any{
				"display_name": name,
				"config":       map[string]any{"email": map[string]any{"addresses": []string{}}},
			})), nil
		},
	},
	AssumedPipeline: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, p := range s.Pipelines {
				if p.Name == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.PipelineCreate(assumeRequest(map[string]any{
				"name":       name,
				"serverless": true,
			})), nil
		},
	},
	AssumedDashboard: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, d := range s.LegacyDashboards {
				if d.Name == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.addLegacyDashboard(name), nil
		},
	},
	AssumedAlert: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, a := range s.SqlAlerts {
				if a.DisplayName == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.addSqlAlert(name), nil
		},
	},
	AssumedQuery: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			for id, q := range s.SqlQueries {
				if q.DisplayName == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.addSqlQuery(name), nil
		},
	},
	AssumedMetastore: {
		find: func(s *FakeWorkspace, name string) []string {
			var ids []string
			// The metastore assigned to the workspace is listed too.
			if name == testMetastoreName {
				ids = append(ids, TestMetastore.MetastoreId)
			}
			for id, m := range s.Metastores {
				if m.Name == name {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.addMetastore(name), nil
		},
	},
	AssumedUsagePolicy: {
		find: func(s *FakeWorkspace, name string) []string {
			// The lookup matches names case-insensitively, without surrounding spaces.
			var ids []string
			for id, p := range s.UsagePolicies {
				if strings.EqualFold(strings.TrimSpace(p.PolicyName), strings.TrimSpace(name)) {
					ids = append(ids, id)
				}
			}
			return ids
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			return s.addUsagePolicy(strings.TrimSpace(name)), nil
		},
	},
	AssumedVolume: {
		find: func(s *FakeWorkspace, name string) []string {
			// VolumesCreate lowercases the schema and volume names, as UC does.
			if catalog, rest, ok := strings.Cut(name, "."); ok {
				name = catalog + "." + strings.ToLower(rest)
			}
			if _, ok := s.Volumes[name]; ok {
				return []string{name}
			}
			return nil
		},
		create: func(s *FakeWorkspace, name string) (any, error) {
			parts := strings.Split(name, ".")
			if len(parts) != 3 {
				return nil, fmt.Errorf("volume %q: want <catalog>.<schema>.<volume>", name)
			}
			return s.VolumesCreate(assumeRequest(map[string]any{
				"catalog_name": parts[0],
				"schema_name":  parts[1],
				"name":         parts[2],
				"volume_type":  "MANAGED",
			})), nil
		},
	},
}

// Assume makes sure the workspace has an object of kind called name, which a bundle expects
// to exist without defining it. It returns the object's ID and whether the object is assumed:
// made by Assume, now or by an earlier command, rather than by a client. An object a client
// made is left as it is; with several of that name, Assume makes none and the caller's own
// lookup reports them. Two calls for the same object make it once.
func (s *FakeWorkspace) Assume(kind, name string) (id string, assumed bool, err error) {
	a, ok := assumables[kind]
	if !ok {
		return "", false, fmt.Errorf("%w: %s", ErrCannotAssume, kind)
	}

	// Held across the check and the creation, which takes the workspace's lock itself.
	s.assumeMu.Lock()
	defer s.assumeMu.Unlock()

	unlock := s.LockUnlock()
	ids := a.find(s, name)
	assumed = s.Assumed[kind][name]
	unlock()
	if len(ids) > 0 {
		return ids[0], assumed, nil
	}

	resp, err := a.create(s, name)
	if err != nil {
		return "", false, err
	}
	if r, ok := resp.(Response); ok && r.StatusCode >= 400 {
		body, _ := json.Marshal(r.Body)
		return "", false, fmt.Errorf("cannot make %s %q in the fake workspace: %d %s", kind, name, r.StatusCode, body)
	}

	defer s.LockUnlock()()
	ids = a.find(s, name)
	if len(ids) != 1 {
		return "", false, fmt.Errorf("cannot make %s %q in the fake workspace", kind, name)
	}
	if s.Assumed == nil {
		s.Assumed = map[string]map[string]bool{}
	}
	if s.Assumed[kind] == nil {
		s.Assumed[kind] = map[string]bool{}
	}
	s.Assumed[kind][name] = true
	return ids[0], true, nil
}

// assumeRequest is a request to a handler from the fake itself, as the standard test user.
func assumeRequest(body map[string]any) Request {
	data, _ := json.Marshal(body)
	return Request{Body: data, Token: embeddedToken}
}
