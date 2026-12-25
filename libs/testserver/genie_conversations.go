package testserver

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/dashboards"
)

type genieConversation struct {
	dashboards.GenieConversation
	// The test user and guest service principal share a numeric ID.
	owner    string
	mode     dashboards.GenieConversationType
	messages map[string]*genieMessage
}

type genieMessage struct {
	dashboards.GenieMessage
	comments  []dashboards.GenieMessageComment
	downloads map[string]genieDownload
}

func (r genieRequest) startConversation(
	content string, mode dashboards.GenieConversationType,
) *genieConversation {
	now := r.nowMilli()
	c := &genieConversation{
		SpaceId:              r.space.SpaceId,
		ConversationId:       r.Workspace.nextDashboardID(),
		Title:                content,
		UserId:               int(r.userID),
		CreatedTimestamp:     now,
		LastUpdatedTimestamp: now,
		owner:                r.userName,
		mode:                 mode,
		messages:             make(map[string]*genieMessage),
	}
	r.space.conversations[c.ConversationId] = c
	return c
}

func (r genieRequest) addMessage(content string) *genieMessage {
	now := r.nowMilli()
	m := &genieMessage{
		SpaceId:              r.space.SpaceId,
		ConversationId:       r.conversation.ConversationId,
		MessageId:            r.Workspace.nextDashboardID(),
		Content:              content,
		UserId:               r.userID,
		CreatedTimestamp:     now,
		LastUpdatedTimestamp: now,
		Status:               dashboards.MessageStatusSubmitted,
	}
	r.conversation.messages[m.MessageId] = m
	r.conversation.LastUpdatedTimestamp = now
	return m
}

func (s *Server) genieCreateMessage(r genieRequest) any {
	var body dashboards.GenieCreateConversationMessageRequest
	if err := json.Unmarshal(r.Body, &body); err != nil || body.Content == "" {
		return genieInvalid("Message content is required")
	}
	config, err := r.space.config()
	if err != nil {
		return genieInvalid(err.Error())
	}
	start := r.conversation == nil
	if start {
		r.conversation = r.startConversation(body.Content,
			dashboards.GenieConversationTypeGenieConversationTypeChat)
	}
	m := r.addMessage(body.Content)
	m.Status = dashboards.MessageStatusCompleted
	if query := config.query(body.Content); query != "" {
		s.runGenieQuery(r.space, m, r.Workspace.nextDashboardID(), query)
	}
	if !start {
		return m.GenieMessage
	}
	conversation := r.conversation.GenieConversation
	message := m.GenieMessage
	return dashboards.GenieStartConversationResponse{
		ConversationId: conversation.ConversationId,
		Conversation:   &conversation,
		MessageId:      message.MessageId,
		Message:        &message,
	}
}

func genieStartResponse(r genieRequest) any {
	var body struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(r.Body, &body); err != nil || body.Content == "" {
		return genieInvalid("Response input is required")
	}
	r.conversation = r.startConversation(body.Content,
		dashboards.GenieConversationTypeGenieConversationTypeAgent)
	return r.addMessage(body.Content).GenieMessage
}

func genieCancelResponse(r genieRequest) any {
	if r.conversation.mode != dashboards.GenieConversationTypeGenieConversationTypeAgent {
		return genieNotFound("agent response")
	}
	if r.message.Status != dashboards.MessageStatusSubmitted {
		return apiError(409, "INVALID_STATE", "Response is no longer in flight")
	}
	r.message.Status = dashboards.MessageStatusCancelled
	r.message.LastUpdatedTimestamp = r.nowMilli()
	return r.message.GenieMessage
}

func genieListConversations(r genieRequest) any {
	all := r.URL.Query().Get("include_all") == "true"
	conversations := slices.Collect(maps.Values(r.space.conversations))
	slices.SortFunc(conversations, func(a, b *genieConversation) int {
		if all {
			return cmp.Compare(b.CreatedTimestamp, a.CreatedTimestamp)
		}
		return cmp.Compare(b.LastUpdatedTimestamp, a.LastUpdatedTimestamp)
	})
	var summaries []dashboards.GenieConversationSummary
	for _, c := range conversations {
		if all || c.owner == r.userName {
			summaries = append(summaries, dashboards.GenieConversationSummary{
				ConversationId:   c.ConversationId,
				AgentType:        c.mode,
				Title:            c.Title,
				CreatedTimestamp: c.CreatedTimestamp,
			})
		}
	}
	return geniePage(r.Request, "conversations", summaries)
}

func genieDeleteConversation(r genieRequest) any {
	delete(r.space.conversations, r.conversation.ConversationId)
	return Response{}
}

func (s *Server) genieGetMessage(r genieRequest) any {
	// Polling the message is how the SDK waiter observes SQL progress.
	if r.message.Status == dashboards.MessageStatusExecutingQuery {
		s.pollGenieQuery(r.message, r.queryAttachment())
	}
	return r.message.GenieMessage
}

func genieListMessages(r genieRequest) any {
	var messages []dashboards.GenieMessage
	for _, m := range listChildren(r.conversation.messages, "") {
		messages = append(messages, m.GenieMessage)
	}
	return geniePage(r.Request, "messages", messages)
}

func genieDeleteMessage(r genieRequest) any {
	delete(r.conversation.messages, r.message.MessageId)
	return Response{}
}

func (r genieRequest) addComment(content string) dashboards.GenieMessageComment {
	comment := dashboards.GenieMessageComment{
		SpaceId:          r.space.SpaceId,
		ConversationId:   r.conversation.ConversationId,
		MessageId:        r.message.MessageId,
		MessageCommentId: r.Workspace.nextDashboardID(),
		Content:          content,
		UserId:           r.userID,
		CreatedTimestamp: r.nowMilli(),
	}
	r.message.comments = append(r.message.comments, comment)
	return comment
}

func genieCreateComment(r genieRequest) any {
	var body dashboards.GenieCreateMessageCommentRequest
	if err := json.Unmarshal(r.Body, &body); err != nil ||
		strings.TrimSpace(body.Content) == "" {
		return genieInvalid("Comment content is required")
	}
	return r.addComment(body.Content)
}

func genieListComments(r genieRequest) any {
	if r.message != nil {
		return geniePage(r.Request, "comments", r.message.comments)
	}
	var comments []dashboards.GenieMessageComment
	for _, m := range r.conversation.messages {
		comments = append(comments, m.comments...)
	}
	slices.SortFunc(comments, func(a, b dashboards.GenieMessageComment) int {
		return cmp.Compare(a.CreatedTimestamp, b.CreatedTimestamp)
	})
	return geniePage(r.Request, "comments", comments)
}

func genieFeedback(r genieRequest) any {
	var body dashboards.GenieSendMessageFeedbackRequest
	if err := json.Unmarshal(r.Body, &body); err != nil {
		return genieInvalid(err.Error())
	}
	if err := body.Rating.Set(string(body.Rating)); err != nil {
		return genieInvalid(err.Error())
	}
	r.message.Feedback = &dashboards.GenieFeedback{
		Rating:  body.Rating,
		Comment: body.Comment,
	}
	if body.Comment != "" {
		r.addComment(body.Comment)
	}
	return Response{}
}
