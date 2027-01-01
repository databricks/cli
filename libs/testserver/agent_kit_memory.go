package testserver

import (
	"cmp"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/agentkit"
)

type agentMemoryStore struct {
	info        agentkit.ManagedMemoryStore
	permissions agentPermissions
	entries     map[string]agentkit.ManagedMemoryEntry
}

var memoryStoreID = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile("^[a-z][a-z0-9-]{1,54}[a-z0-9]$")
})

var memoryEntryID = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile("^[a-zA-Z0-9_-]{1,255}$")
})

func createMemoryStore(req Request) any {
	id := req.URL.Query().Get("managed_memory_store_id")
	if !memoryStoreID().MatchString(id) {
		return invalidParameter("Invalid managed_memory_store_id.")
	}
	var input agentkit.ManagedMemoryStore
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}

	defer req.Workspace.LockUnlock()()
	name := "memory-stores/" + id
	if req.Workspace.memoryStores[name] != nil {
		return agentConflict(name)
	}
	now := nowTime(req.Workspace)
	info := agentkit.ManagedMemoryStore{
		Name:          name,
		DisplayName:   input.DisplayName,
		Description:   input.Description,
		CreatorUserId: userForToken(req.Token).Id,
		CreateTime:    now,
		UpdateTime:    now,
	}
	req.Workspace.memoryStores[name] = &agentMemoryStore{
		info:        info,
		permissions: newAgentPermissions(req),
		entries:     make(map[string]agentkit.ManagedMemoryEntry),
	}
	return info
}

func listMemoryStores(req Request) any {
	defer req.Workspace.LockUnlock()()
	stores := listChildren(req.Workspace.memoryStores, "memory-stores/")
	page, token, invalid := agentPage(req, stores, 10, 100)
	if invalid != nil {
		return *invalid
	}
	result := agentkit.ListManagedMemoryStoresResponse{NextPageToken: token}
	for _, store := range page {
		result.ManagedMemoryStores = append(result.ManagedMemoryStores, store.info)
	}
	return result
}

func withMemoryStore(handler func(*agentMemoryStore, Request) any) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()
		name := "memory-stores/" + req.Vars["memoryStore"]
		store := req.Workspace.memoryStores[name]
		if store == nil {
			return namedResourceNotFound(name)
		}
		return handler(store, req)
	}
}

func (s *agentMemoryStore) get(req Request) any {
	return s.info
}

func (s *agentMemoryStore) delete(req Request) any {
	delete(req.Workspace.memoryStores, s.info.Name)
	return struct{}{}
}

func validMemoryPath(p string) bool {
	return strings.HasPrefix(p, "/") && p != "/" && path.Clean(p) == p
}

func (s *agentMemoryStore) createEntry(req Request) any {
	var input agentkit.ManagedMemoryEntry
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	if input.ActorId == "" || !validMemoryPath(input.Path) {
		return invalidParameter("An actor_id and an absolute memory path are required.")
	}
	id := req.URL.Query().Get("managed_memory_entry_id")
	if id == "" {
		id = req.Workspace.nextUUID()
	} else if !memoryEntryID().MatchString(id) {
		return invalidParameter("Invalid managed_memory_entry_id.")
	}
	if _, exists := s.entries[id]; exists {
		return agentConflict(s.info.Name + "/entries/" + id)
	}
	// The service ignores the deprecated session_id, including for uniqueness.
	for _, existing := range s.entries {
		if existing.ActorId == input.ActorId && existing.Path == input.Path {
			return agentConflict(existing.Name)
		}
	}
	entry := s.newEntry(req.Workspace, id, input)
	s.entries[id] = entry
	return entry
}

func (s *agentMemoryStore) newEntry(
	ws *FakeWorkspace, id string, input agentkit.ManagedMemoryEntry,
) agentkit.ManagedMemoryEntry {
	now := nowTime(ws)
	return agentkit.ManagedMemoryEntry{
		Name:        s.info.Name + "/entries/" + id,
		ActorId:     input.ActorId,
		Path:        input.Path,
		Content:     input.Content,
		Description: input.Description,
		SourceType: cmp.Or(input.SourceType,
			agentkit.ManagedMemoryEntrySourceTypeManagedMemoryEntrySourceTypeAgent),
		CreateTime: now,
		UpdateTime: now,
	}
}

func memoryView(
	entry agentkit.ManagedMemoryEntry, view agentkit.ManagedMemoryEntryView,
) agentkit.ManagedMemoryEntry {
	if view == agentkit.ManagedMemoryEntryViewManagedMemoryEntryViewBasic {
		entry.Content = ""
	}
	return entry
}

func (s *agentMemoryStore) getEntry(req Request) any {
	id := req.Vars["entry"]
	entry, ok := s.entries[id]
	if !ok {
		return namedResourceNotFound(s.info.Name + "/entries/" + id)
	}
	return memoryView(entry, agentkit.ManagedMemoryEntryView(req.URL.Query().Get("view")))
}

func (s *agentMemoryStore) deleteEntry(req Request) any {
	id := req.Vars["entry"]
	if _, ok := s.entries[id]; !ok {
		return namedResourceNotFound(s.info.Name + "/entries/" + id)
	}
	delete(s.entries, id)
	return struct{}{}
}

func (s *agentMemoryStore) actorEntries(
	actor, prefix string,
) ([]agentkit.ManagedMemoryEntry, *Response) {
	if prefix != "" && !validMemoryPath(prefix) {
		resp := invalidParameter("Invalid path_prefix.")
		return nil, &resp
	}
	var entries []agentkit.ManagedMemoryEntry
	for _, entry := range listChildren(s.entries, "") {
		if entry.ActorId != actor {
			continue
		}
		// The fake matches the path itself and its descendants on both routes.
		if entry.Path == prefix || strings.HasPrefix(entry.Path, prefix+"/") {
			entries = append(entries, entry)
		}
	}
	slices.SortStableFunc(entries, func(a, b agentkit.ManagedMemoryEntry) int {
		return a.CreateTime.AsTime().Compare(b.CreateTime.AsTime())
	})
	return entries, nil
}

func (s *agentMemoryStore) listEntries(req Request) any {
	query := req.URL.Query()
	if query.Get("actor_id") == "" {
		return invalidParameter("An actor_id is required.")
	}
	entries, invalid := s.actorEntries(query.Get("actor_id"), query.Get("path_prefix"))
	if invalid != nil {
		return *invalid
	}
	page, token, invalid := agentPage(req, entries, 10, 100)
	if invalid != nil {
		return *invalid
	}
	view := agentkit.ManagedMemoryEntryView(query.Get("view"))
	for i, entry := range page {
		page[i] = memoryView(entry, view)
	}
	return agentkit.ListManagedMemoryEntriesResponse{
		ManagedMemoryEntries: page,
		NextPageToken:        token,
	}
}

func (s *agentMemoryStore) search(req Request) any {
	var search agentkit.SearchManagedMemoryEntriesRequest
	if err := json.Unmarshal(req.Body, &search); err != nil {
		return invalidParameter(err.Error())
	}
	if search.ActorId == "" || search.Query == "" {
		return invalidParameter("An actor_id and query are required.")
	}
	if search.Limit != 0 && search.PageSize != 0 && search.Limit != search.PageSize {
		return invalidParameter("The limit and page_size must match.")
	}
	size := cmp.Or(search.PageSize, search.Limit, 10)
	if size < 1 || size > 100 {
		return invalidParameter("Invalid page_size.")
	}

	entries, invalid := s.actorEntries(search.ActorId, search.PathPrefix)
	if invalid != nil {
		return *invalid
	}
	// Use literal match counts for reproducible ranking without a search model.
	query := strings.ToLower(search.Query)
	var results []agentkit.ManagedMemoryEntrySearchResult
	for _, entry := range entries {
		score := strings.Count(strings.ToLower(entry.Content), query) +
			strings.Count(strings.ToLower(entry.Description), query)
		if score > 0 {
			hit := memoryView(entry, search.View)
			results = append(results, agentkit.ManagedMemoryEntrySearchResult{
				ManagedMemoryEntry: &hit,
				Score:              float64(score),
			})
		}
	}
	slices.SortStableFunc(results, func(a, b agentkit.ManagedMemoryEntrySearchResult) int {
		return cmp.Compare(b.Score, a.Score)
	})
	// SearchManagedMemoryEntriesRequest reserves page_token but returns only the top N.
	result := agentkit.SearchManagedMemoryEntriesResponse{
		Results: results[:min(size, len(results))],
	}
	for _, hit := range result.Results {
		result.ManagedMemoryEntries = append(result.ManagedMemoryEntries,
			*hit.ManagedMemoryEntry)
	}
	return result
}

// Treat each user message as one memory so extraction depends on the saved transcript.
func (s *agentSession) extract(req Request) any {
	var input agentkit.ExtractMemoriesRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	store := req.Workspace.memoryStores[input.MemoryStore]
	if store == nil {
		return namedResourceNotFound(input.MemoryStore)
	}
	result := agentkit.ExtractMemoriesResponse{
		Name: s.info.Name + "/extractions/" + req.Workspace.nextUUID(),
	}
	for _, item := range s.items {
		var message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		if json.Unmarshal(item.Data, &message) != nil ||
			message.Role != "user" || message.Content == "" {
			continue
		}
		id := req.Workspace.nextUUID()
		entry := store.newEntry(req.Workspace, id, agentkit.ManagedMemoryEntry{
			ActorId: s.info.ActorId,
			Path:    "/extracted/" + id,
			Content: message.Content,
		})
		if !input.DryRun {
			store.entries[id] = entry
		}
		result.Entries = append(result.Entries, entry)
	}
	return result
}
