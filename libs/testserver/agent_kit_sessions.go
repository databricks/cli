package testserver

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/agentkit"
)

type agentSessionStore struct {
	info        agentkit.SessionStore
	permissions agentPermissions
	sessions    map[string]*agentSession
}

type agentSession struct {
	info  agentkit.Session
	items []agentkit.SessionItem
}

var sessionStoreID = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile("^[a-z][a-z0-9-]{2,54}$")
})

func createSessionStore(req Request) any {
	id := req.URL.Query().Get("session_store_id")
	if !sessionStoreID().MatchString(id) {
		return invalidParameter("Invalid session_store_id.")
	}
	var input agentkit.SessionStore
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}

	defer req.Workspace.LockUnlock()()
	name := "session-stores/" + id
	if req.Workspace.sessionStores[name] != nil {
		return agentConflict(name)
	}
	now := nowTime(req.Workspace)
	info := agentkit.SessionStore{
		Name:          name,
		Description:   input.Description,
		Metadata:      input.Metadata,
		CreatorUserId: userForToken(req.Token).Id,
		CreateTime:    now,
		UpdateTime:    now,
	}
	req.Workspace.sessionStores[name] = &agentSessionStore{
		info:        info,
		permissions: newAgentPermissions(req),
		sessions:    make(map[string]*agentSession),
	}
	return info
}

func listSessionStores(req Request) any {
	defer req.Workspace.LockUnlock()()
	stores := listChildren(req.Workspace.sessionStores, "session-stores/")
	page, token, invalid := agentPage(req, stores, 10, 100)
	if invalid != nil {
		return *invalid
	}
	result := agentkit.ListSessionStoresResponse{NextPageToken: token}
	for _, store := range page {
		result.SessionStores = append(result.SessionStores, store.info)
	}
	return result
}

func withSessionStore(handler func(*agentSessionStore, Request) any) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()
		name := "session-stores/" + req.Vars["sessionStore"]
		store := req.Workspace.sessionStores[name]
		if store == nil {
			return namedResourceNotFound(name)
		}
		return handler(store, req)
	}
}

func withSession(handler func(*agentSession, Request) any) HandlerFunc {
	return withSessionStore(func(store *agentSessionStore, req Request) any {
		id := req.Vars["session"]
		session := store.sessions[id]
		if session == nil {
			return namedResourceNotFound(store.info.Name + "/sessions/" + id)
		}
		return handler(session, req)
	})
}

func (s *agentSessionStore) get(req Request) any {
	return s.info
}

func (s *agentSessionStore) delete(req Request) any {
	delete(req.Workspace.sessionStores, s.info.Name)
	return struct{}{}
}

func (s *agentSessionStore) newSession(
	ws *FakeWorkspace, id string, input agentkit.Session,
) (*agentSession, *Response) {
	if input.ActorId == "" {
		resp := invalidParameter("An actor_id is required.")
		return nil, &resp
	}
	if id == "" {
		id = ws.nextUUID()
	}
	name := s.info.Name + "/sessions/" + id
	if s.sessions[id] != nil {
		resp := agentConflict(name)
		return nil, &resp
	}
	root := id
	if input.ParentSessionId != "" {
		parent := s.sessions[input.ParentSessionId]
		if parent == nil {
			resp := namedResourceNotFound(s.info.Name + "/sessions/" + input.ParentSessionId)
			return nil, &resp
		}
		if parent.info.ActorId != input.ActorId {
			resp := invalidParameter("A child session must use its parent's actor_id.")
			return nil, &resp
		}
		root = parent.info.RootSessionId
	}
	now := nowTime(ws)
	session := &agentSession{info: agentkit.Session{
		Name:             name,
		SessionId:        id,
		ActorId:          input.ActorId,
		Metadata:         input.Metadata,
		ParentSessionId:  input.ParentSessionId,
		RootSessionId:    root,
		CreateTime:       now,
		UpdateTime:       now,
		LastActivityTime: now,
	}}
	s.sessions[id] = session
	return session, nil
}

func (s *agentSessionStore) createSession(req Request) any {
	var input agentkit.Session
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	session, invalid := s.newSession(req.Workspace, req.URL.Query().Get("session_id"), input)
	if invalid != nil {
		return *invalid
	}
	return session.info
}

func (s *agentSessionStore) fork(req Request) any {
	var input agentkit.ForkSessionRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	source := s.sessions[input.SourceSessionId]
	if source == nil {
		return namedResourceNotFound(s.info.Name + "/sessions/" + input.SourceSessionId)
	}
	items := source.items
	if input.UpToItemId != "" {
		last := slices.IndexFunc(items, func(item agentkit.SessionItem) bool {
			return item.ItemId == input.UpToItemId
		})
		if last < 0 {
			return namedResourceNotFound(input.UpToItemId)
		}
		items = items[:last+1]
	}
	fork, invalid := s.newSession(req.Workspace, input.SessionId, agentkit.Session{
		ActorId:  input.ActorId,
		Metadata: input.Metadata,
	})
	if invalid != nil {
		return *invalid
	}
	// A fork preserves commit times but has its own history and item IDs.
	fork.items = slices.Clone(items)
	for i := range fork.items {
		fork.items[i].ItemId = req.Workspace.nextUUID()
	}
	info := fork.info
	return agentkit.ForkSessionResponse{Session: &info}
}

func (s *agentSession) get(req Request) any {
	return s.info
}

func (s *agentSessionStore) listSessions(req Request) any {
	query := req.URL.Query()
	var actor string
	if filter := query.Get("filter"); filter != "" {
		key, value, ok := strings.Cut(filter, "=")
		var err error
		actor, err = strconv.Unquote(strings.TrimSpace(value))
		if !ok || strings.TrimSpace(key) != "actor_id" || err != nil || actor == "" {
			return invalidParameter("Expected an actor_id equality filter.")
		}
	}
	var sessions []agentkit.Session
	for _, session := range listChildren(s.sessions, "") {
		if actor == "" || session.info.ActorId == actor {
			sessions = append(sessions, session.info)
		}
	}
	order := query.Get("order_by")
	switch order {
	case "", "last_activity_time", "last_activity_time asc", "last_activity_time desc":
		slices.SortStableFunc(sessions, func(a, b agentkit.Session) int {
			return a.LastActivityTime.AsTime().Compare(b.LastActivityTime.AsTime())
		})
	case "create_time", "create_time asc", "create_time desc":
		slices.SortStableFunc(sessions, func(a, b agentkit.Session) int {
			return a.CreateTime.AsTime().Compare(b.CreateTime.AsTime())
		})
	default:
		return invalidParameter("Invalid session order_by.")
	}
	if order == "" || strings.HasSuffix(order, " desc") {
		slices.Reverse(sessions)
	}
	page, token, invalid := agentPage(req, sessions, 10, 100)
	if invalid != nil {
		return *invalid
	}
	return agentkit.ListSessionsResponse{Sessions: page, NextPageToken: token}
}

func (s *agentSessionStore) deleteSession(req Request) any {
	id := req.Vars["session"]
	if s.sessions[id] == nil {
		return namedResourceNotFound(s.info.Name + "/sessions/" + id)
	}
	s.deleteTree(id)
	return struct{}{}
}

func (s *agentSessionStore) deleteTree(id string) {
	delete(s.sessions, id)
	for child, session := range s.sessions {
		if session.info.ParentSessionId == id {
			s.deleteTree(child)
		}
	}
}

func (s *agentSession) appendItems(req Request) any {
	var input agentkit.AppendSessionItemsRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	if len(input.Items) == 0 {
		return invalidParameter("Items are required.")
	}
	now := nowTime(req.Workspace)
	for i, item := range input.Items {
		if len(item.Data) == 0 || string(item.Data) == "null" {
			return invalidParameter("Each item must have data.")
		}
		input.Items[i].ItemId = req.Workspace.nextUUID()
		input.Items[i].CreateTime = now
	}
	s.items = append(s.items, input.Items...)
	s.info.LastActivityTime = now
	return agentkit.AppendSessionItemsResponse{SessionItems: input.Items}
}

func (s *agentSession) listItems(req Request) any {
	items := slices.Clone(s.items)
	switch req.URL.Query().Get("order_by") {
	case "", "create_time desc":
		slices.Reverse(items)
	case "create_time asc":
	default:
		return invalidParameter("Invalid item order_by.")
	}
	page, token, invalid := agentPage(req, items, 10, 100)
	if invalid != nil {
		return *invalid
	}
	return agentkit.ListSessionItemsResponse{SessionItems: page, NextPageToken: token}
}

func (s *agentSession) popItem(req Request) any {
	if len(s.items) == 0 {
		return agentkit.PopSessionItemResponse{}
	}
	last := len(s.items) - 1
	item := s.items[last]
	s.items = s.items[:last]
	s.info.LastActivityTime = nowTime(req.Workspace)
	return agentkit.PopSessionItemResponse{Item: &item}
}

func (s *agentSession) clearItems(req Request) any {
	s.items = nil
	s.info.LastActivityTime = nowTime(req.Workspace)
	return agentkit.ClearSessionItemsResponse{}
}
