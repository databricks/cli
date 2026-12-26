package testserver

import (
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/dashboards"
)

type dashboardSchedule struct {
	dashboards.Schedule
	version       int
	subscriptions map[string]dashboards.Subscription
}

func addDashboardScheduleHandlers(server *Server) {
	const schedules = "/api/2.0/lakeview/dashboards/{dashboard_id}/schedules"
	const schedule = schedules + "/{schedule_id}"
	const subscriptions = schedule + "/subscriptions"
	const subscription = subscriptions + "/{subscription_id}"
	server.Handle("POST", schedules, createDashboardSchedule)
	server.Handle("GET", schedules, listDashboardSchedules)
	server.Handle("GET", schedule, withSchedule((*dashboardSchedule).get))
	server.Handle("PUT", schedule, withSchedule((*dashboardSchedule).update))
	server.Handle("DELETE", schedule, withSchedule((*dashboardSchedule).delete))
	server.Handle("POST", subscriptions, withSchedule((*dashboardSchedule).subscribe))
	server.Handle("GET", subscriptions, withSchedule((*dashboardSchedule).listSubscriptions))
	server.Handle("GET", subscription, withSchedule((*dashboardSchedule).getSubscription))
	server.Handle("DELETE", subscription, withSchedule((*dashboardSchedule).unsubscribe))
}

func withSchedule(handle func(*dashboardSchedule, Request) Response) HandlerFunc {
	return func(req Request) any {
		s := req.Workspace
		defer s.LockUnlock()()
		id := req.Vars["schedule_id"]
		schedule, ok := s.Schedules[req.Vars["dashboard_id"]][id]
		if !ok {
			return resourceNotFound[dashboards.Schedule](id)
		}
		return handle(schedule, req)
	}
}

func (s *dashboardSchedule) touch(w *FakeWorkspace) {
	s.version++
	s.Etag = strconv.Itoa(s.version)
	s.UpdateTime = w.nextTimestamp()
	if s.PauseStatus == "" {
		s.PauseStatus = dashboards.SchedulePauseStatusUnpaused
	}
}

func readSchedule(req Request) (dashboards.Schedule, *Response) {
	var schedule dashboards.Schedule
	if err := json.Unmarshal(req.Body, &schedule); err != nil {
		failure := apiError(400, "MALFORMED_REQUEST", err.Error())
		return schedule, &failure
	}
	cron := schedule.CronSchedule
	if cron.QuartzCronExpression == "" || cron.TimezoneId == "" {
		failure := apiError(400, "INVALID_PARAMETER_VALUE",
			"A schedule requires a cron expression and time zone")
		return schedule, &failure
	}
	return schedule, nil
}

func createDashboardSchedule(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	id := req.Vars["dashboard_id"]
	if _, ok := s.PublishedDashboards[id]; !ok {
		return resourceNotFound[dashboards.PublishedDashboard](id)
	}

	schedule, invalid := readSchedule(req)
	if invalid != nil {
		return *invalid
	}
	if schedule.Etag != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Cannot set etag on create")
	}
	schedule.DashboardId = id
	schedule.ScheduleId = s.nextUUID()
	schedule.CreateTime = s.nextTimestamp()
	created := &dashboardSchedule{
		Schedule:      schedule,
		subscriptions: map[string]dashboards.Subscription{},
	}
	created.touch(s)
	s.Schedules[id][created.ScheduleId] = created
	return created.Schedule
}

func listDashboardSchedules(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	id := req.Vars["dashboard_id"]
	schedules, ok := s.Schedules[id]
	if !ok {
		return resourceNotFound[dashboards.Dashboard](id)
	}
	var items []dashboards.Schedule
	for _, schedule := range listChildren(schedules, "") {
		items = append(items, schedule.Schedule)
	}
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return dashboards.ListSchedulesResponse{Schedules: page, NextPageToken: token}
}

func (s *dashboardSchedule) get(Request) Response {
	return Response{Body: s.Schedule}
}

func (s *dashboardSchedule) update(req Request) Response {
	schedule, invalid := readSchedule(req)
	if invalid != nil {
		return *invalid
	}
	if schedule.Etag != s.Etag {
		return apiError(409, "ABORTED", "Schedule etag does not match")
	}
	schedule.DashboardId = s.DashboardId
	schedule.ScheduleId = s.ScheduleId
	schedule.CreateTime = s.CreateTime
	s.Schedule = schedule
	s.touch(req.Workspace)
	return Response{Body: s.Schedule}
}

func (s *dashboardSchedule) delete(req Request) Response {
	if tag := req.URL.Query().Get("etag"); tag != "" && tag != s.Etag {
		return apiError(409, "ABORTED", "Schedule etag does not match")
	}
	delete(req.Workspace.Schedules[s.DashboardId], s.ScheduleId)
	return Response{}
}

func (s *dashboardSchedule) subscribe(req Request) Response {
	var sub dashboards.Subscription
	if err := json.Unmarshal(req.Body, &sub); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	subscriber := sub.Subscriber
	if (subscriber.UserSubscriber == nil) == (subscriber.DestinationSubscriber == nil) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Expected one subscriber")
	}
	if sub.Etag != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Cannot set etag on create")
	}
	embedded := req.Workspace.PublishedDashboards[s.DashboardId].EmbedCredentials
	userID, _ := strconv.ParseInt(req.Workspace.CurrentUser().Id, 10, 64)
	user := subscriber.UserSubscriber
	if !embedded && (user == nil || user.UserId != userID) {
		return apiError(403, "PERMISSION_DENIED",
			"Without embedded credentials, you can only subscribe yourself")
	}
	// Lakeview disallows refresh-only subscriptions with embedded credentials.
	if sub.SkipNotify && embedded {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Cannot skip notifications with embedded credentials")
	}
	// Lakeview returns the original subscription for a repeat request.
	for _, existing := range s.subscriptions {
		if reflect.DeepEqual(existing.Subscriber, subscriber) {
			return Response{Body: existing}
		}
	}
	sub.SubscriptionId = req.Workspace.nextUUID()
	sub.DashboardId = s.DashboardId
	sub.ScheduleId = s.ScheduleId
	sub.CreatedByUserId = userID
	sub.CreateTime = req.Workspace.nextTimestamp()
	sub.UpdateTime = sub.CreateTime
	sub.Etag = "1"
	s.subscriptions[sub.SubscriptionId] = sub
	return Response{Body: sub}
}

func (s *dashboardSchedule) listSubscriptions(req Request) Response {
	items := listChildren(s.subscriptions, "")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: dashboards.ListSubscriptionsResponse{
		Subscriptions: page, NextPageToken: token,
	}}
}

func (s *dashboardSchedule) getSubscription(req Request) Response {
	id := req.Vars["subscription_id"]
	sub, ok := s.subscriptions[id]
	if !ok {
		return resourceNotFound[dashboards.Subscription](id)
	}
	return Response{Body: sub}
}

func (s *dashboardSchedule) unsubscribe(req Request) Response {
	id := req.Vars["subscription_id"]
	sub, ok := s.subscriptions[id]
	if !ok {
		return resourceNotFound[dashboards.Subscription](id)
	}
	if tag := req.URL.Query().Get("etag"); tag != "" && tag != sub.Etag {
		return apiError(409, "ABORTED", "Subscription etag does not match")
	}
	delete(s.subscriptions, id)
	return Response{}
}
