package main

import (
	"strings"
	"testing"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitPlanner is testPlanner with sdk-go's StartWidget, which returns a waiter that polls
// GetWidget, and with the state and the health of a widget on both SDKs.
func waitPlanner() *modularPlanner {
	p := testPlanner()
	p.climod.Methods["widgets/v1.StartWidget"] = &climodMethod{
		JoinKey:      "POST /api/2.0/widgets/{}/start",
		PathParams:   []string{"id"},
		Package:      "github.com/databricks/sdk-go/widgets/v1",
		Constructor:  "NewClient",
		Method:       "StartWidget",
		Request:      "widgets/v1.StartWidgetRequest",
		Response:     "widgets/v1.StartWidgetResponse",
		RequestJSON:  true,
		ResponseJSON: true,
		Wait:         &climodWaiter{Result: "widgets/v1.Widget"},
	}
	p.byKey["POST /api/2.0/widgets/{}/start"] = p.climod.Methods["widgets/v1.StartWidget"]
	p.climod.Schemas["widgets/v1.StartWidgetRequest"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"id": str("Id")},
	}
	p.climod.Schemas["widgets/v1.StartWidgetResponse"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"id": str("Id")},
	}
	widget := p.climod.Schemas["widgets/v1.Widget"].Fields
	widget["state"] = &sdkgo.Field{Go: "State", Type: sdkgo.JSONTypeString, Enum: "widgets/v1.State"}
	widget["health"] = &sdkgo.Field{
		Go:      "Health",
		Pointer: true,
		Type:    sdkgo.JSONTypeObject,
		Ref:     "widgets/v1.Health",
	}
	p.climod.Schemas["widgets/v1.Health"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"summary": str("Summary")},
	}
	p.climod.Enums["widgets/v1.State"] = &sdkgo.Enum{Go: "State", Values: []sdkgo.EnumValue{
		{Wire: "STARTING", Go: "State_Starting"},
		{Wire: "RUNNING", Go: "State_Running"},
		{Wire: "FAILED", Go: "State_Failed"},
	}}

	classic := p.classic["compute.Widget"].Fields
	classic["state"] = &clijson.SchemaFieldJSON{Ref: "compute.State"}
	classic["health"] = &clijson.SchemaFieldJSON{Ref: "compute.Health"}
	p.classic["compute.State"] = &clijson.SchemaJSON{Enum: []string{"STARTING", "RUNNING", "FAILED"}}
	p.classic["compute.Health"] = &clijson.SchemaJSON{
		Fields: map[string]*clijson.SchemaFieldJSON{"summary": {}},
	}
	p.classic["compute.StartWidgetResponse"] = &clijson.SchemaJSON{
		Fields: map[string]*clijson.SchemaFieldJSON{"id": {}},
	}
	return p
}

// startWidget is a command that starts a widget and waits until it runs, showing its
// health's summary, as the classic waiter of a warehouse does.
func startWidget() *MethodJSON {
	id := idField()
	return &MethodJSON{
		Name: "Start",
		Verb: "POST",
		Path: "/api/2.0/widgets/{id}/start",
		Request: &EntityJSON{
			PascalName:          "StartWidget",
			RequiredFields:      []*FieldJSON{id},
			RequiredInUrlFields: []*FieldJSON{id},
		},
		Response:                       &EntityJSON{PascalName: "StartWidgetResponse", IsEmptyResponse: true},
		AllFields:                      []*FieldJSON{id},
		RequiredPositionalArguments:    []*FieldJSON{id},
		HasRequiredPositionalArguments: true,
		Wait: &WaitJSON{
			Success:            []*EnumEntryJSON{{Content: "RUNNING"}},
			Timeout:            20,
			ComplexMessagePath: true,
			Poll:               &PollJSON{Response: &PascalRef{PascalName: "Widget"}},
			StatusPath:         []*FieldRef{{PascalName: "State"}},
			MessagePath:        []*FieldRef{{PascalName: "Health"}, {PascalName: "Summary"}},
			MessagePathHead:    &FieldRef{PascalName: "Health"},
		},
	}
}

func TestPlanWaitReasons(t *testing.T) {
	testCases := []struct {
		name    string
		change  func(*modularPlanner, *MethodJSON)
		classic classicOnly
	}{
		{
			name:    "a wait that passes every check that cli.json allows",
			change:  func(*modularPlanner, *MethodJSON) {},
			classic: "cli.json gives no failure states or poll binding for the wait",
		},
		{
			name:    "a waiter on a command that doesn't wait",
			change:  func(_ *modularPlanner, m *MethodJSON) { m.Wait = nil },
			classic: "sdk-go's method waits for a state, which the command doesn't",
		},
		{
			name: "a waiter without an object",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.StartWidget"].Wait.Result = ""
			},
			classic: "sdk-go's waiter returns no object",
		},
		{
			name: "a field of the polled object that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.classic["compute.Widget"].Fields["color"] = &clijson.SchemaFieldJSON{}
			},
			classic: "polled object field color isn't in sdk-go's widgets/v1.Widget",
		},
		{
			name: "a status field that sdk-go lacks",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Wait.StatusPath = []*FieldRef{{PascalName: "Phase"}}
			},
			classic: "the wait's status field Phase isn't a field of sdk-go's widgets/v1.Widget",
		},
		{
			name: "a status read through a field that isn't a message",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Wait.StatusPath = []*FieldRef{{PascalName: "Name"}, {PascalName: "State"}}
			},
			classic: "the wait reads its status through Name, which is string in sdk-go",
		},
		{
			name: "a status that isn't a string",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Wait.StatusPath = []*FieldRef{{PascalName: "Health"}}
			},
			classic: "the wait's status field Health is object in sdk-go",
		},
		{
			name: "a success state that sdk-go's enum lacks",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Wait.Success = []*EnumEntryJSON{{Content: "READY"}}
			},
			classic: "the wait's state READY isn't a value of sdk-go's widgets/v1.State",
		},
		{
			name: "a status enum that climod lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				delete(p.climod.Enums, "widgets/v1.State")
			},
			classic: "climod has no enum widgets/v1.State for the wait's status",
		},
		{
			name: "a start response that --no-wait prints",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Response.IsEmptyResponse = false
			},
			classic: "sdk-go's waiter doesn't return the start response, which --no-wait prints",
		},
		{
			name: "a status message head that sdk-go holds by value",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Schemas["widgets/v1.Widget"].Fields["health"].Pointer = false
			},
			classic: "the wait's status message reads through Health, " +
				"which sdk-go holds by value",
		},
		{
			name: "a status message field that sdk-go lacks",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Wait.MessagePath = []*FieldRef{{PascalName: "Health"}, {PascalName: "Note"}}
			},
			classic: "the wait's status message field Note " +
				"isn't a field of sdk-go's widgets/v1.Health",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := waitPlanner()
			m := startWidget()
			tc.change(p, m)
			plan, reason := p.plan(testService(listWidgets(), m), m)
			assert.Nil(t, plan)
			assert.Equal(t, tc.classic, reason)
		})
	}
}

func TestPlanWaitAcceptsAStatusWithoutAnEnum(t *testing.T) {
	p := waitPlanner()
	p.climod.Schemas["widgets/v1.Widget"].Fields["state"].Enum = ""
	p.classic["compute.Widget"].Fields["state"] = &clijson.SchemaFieldJSON{}
	m := startWidget()
	m.Wait.MessagePath = nil
	_, reason := p.plan(testService(listWidgets(), m), m)
	assert.Equal(t, classicOnly("cli.json gives no failure states or poll binding for the wait"), reason)
}

// startWidgetWait is the wait plan of startWidget with what cli.json doesn't give yet:
// the failure states, the poll method and its binding.
func startWidgetWait(p *modularPlanner) *WaitPlan {
	widget := p.climod.Schemas["widgets/v1.Widget"].Fields
	return &WaitPlan{
		Poll:   p.climod.Methods["widgets/v1.GetWidget"],
		Object: "widgets/v1.Widget",
		Bindings: []WaitBinding{{
			Poll:    p.climod.Schemas["widgets/v1.GetWidgetRequest"].Fields["id"],
			Request: p.climod.Schemas["widgets/v1.StartWidgetRequest"].Fields["id"],
		}},
		Success: []string{"RUNNING"},
		Failure: []string{"FAILED"},
		Status:  []*sdkgo.Field{widget["state"]},
		Message: []*sdkgo.Field{widget["health"], p.climod.Schemas["widgets/v1.Health"].Fields["summary"]},
	}
}

func TestServiceTemplateRendersAWait(t *testing.T) {
	p := waitPlanner()
	start := startWidget()
	s := testService(listWidgets(), start)

	// The planner stops before a wait plan, so the test plans the command without its
	// wait and gives it the plan by hand.
	wait := start.Wait
	start.Wait = nil
	p.climod.Methods["widgets/v1.StartWidget"].Wait = nil
	tmpl := serviceTemplate()
	_, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}}, p,
		map[string]bool{"widgets": true}, tmpl)
	require.NoError(t, err)
	require.NotNil(t, start.Modular)
	start.Wait = wait
	plan := start.Modular.ModularPlan
	plan.Wait = startWidgetWait(p)
	s.ModularImports = nil
	imports, err := newServiceImports(tmpl, s)
	require.NoError(t, err)
	start.Modular = newModularJSON(start, plan, p, imports)
	s.ModularImports = imports.list()

	var sb strings.Builder
	require.NoError(t, tmpl.ExecuteTemplate(&sb, "service.go.tmpl", s))
	src, err := formatSource([]byte(stripTrailingWhitespace(sb.String())))
	require.NoError(t, err)
	modular := funcSource(t, string(src), "func newStartModular() *cobra.Command")

	for _, line := range []string{
		"var startSkipWait bool",
		"var startTimeout time.Duration",
		`cmd.Flags().BoolVar(&startSkipWait, "no-wait", startSkipWait, ` +
			"`do not wait to reach RUNNING state`)",
		`cmd.Flags().DurationVar(&startTimeout, "timeout", 20*time.Minute, ` +
			"`maximum amount of time to reach RUNNING state`)",
	} {
		assert.Contains(t, modular, "\t"+line+"\n")
	}
	assert.Contains(t, modular, `
		_, err = c.StartWidget(ctx, startReq)
		if err != nil {
			return err
		}
		if startSkipWait {
			return nil
		}
		info, err := sdkgo.Wait(ctx, startTimeout, sdkgo.WaitFor[widgets.Widget]{
			Poll: func(ctx context.Context) (*widgets.Widget, error) {
				return c.GetWidget(ctx, widgets.GetWidgetRequest{
					Id: startReq.Id,
				})
			},
			Success: []string{"RUNNING"},
			Failure: []string{"FAILED"},
			State: func(r *widgets.Widget) string {
				return string(r.State)
			},
			Message: func(r *widgets.Widget) (string, bool) {
				if r.Health == nil {
					return "", false
				}
				if r.Health.Summary == nil {
					return "", true
				}
				return *r.Health.Summary, true
			},
		})
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), info)
`)

	// The legacy constructor declares the same flags.
	legacy := funcSource(t, string(src), "func newStartLegacy() *cobra.Command")
	assert.Contains(t, legacy, `cmd.Flags().BoolVar(&startSkipWait, "no-wait", startSkipWait, `+
		"`do not wait to reach RUNNING state`)\n")
	assert.Contains(t, legacy, `cmd.Flags().DurationVar(&startTimeout, "timeout", 20*time.Minute, `+
		"`maximum amount of time to reach RUNNING state`)\n")
}

func TestWaitPathJSON(t *testing.T) {
	enum := &sdkgo.Field{Go: "State", Type: sdkgo.JSONTypeString, Enum: "jobs/v2.RunLifeCycleState"}
	optionalEnum := &sdkgo.Field{Go: "State", Pointer: true, Type: sdkgo.JSONTypeString, Enum: "e"}
	runState := &sdkgo.Field{Go: "State", Pointer: true, Type: sdkgo.JSONTypeObject, Ref: "r"}
	lifeCycle := &sdkgo.Field{Go: "LifeCycleState", Type: sdkgo.JSONTypeString, Enum: "e"}
	inline := &sdkgo.Field{Go: "Status", Type: sdkgo.JSONTypeObject, Ref: "s"}
	testCases := []struct {
		name string
		path []*sdkgo.Field
		want ModularPathJSON
	}{
		{
			name: "an enum",
			path: []*sdkgo.Field{enum},
			want: ModularPathJSON{Value: "string(r.State)"},
		},
		{
			name: "an optional enum",
			path: []*sdkgo.Field{optionalEnum},
			want: ModularPathJSON{Guards: []string{"r.State"}, Value: "string(*r.State)"},
		},
		{
			name: "an optional string",
			path: []*sdkgo.Field{str("StateMessage")},
			want: ModularPathJSON{Guards: []string{"r.StateMessage"}, Value: "*r.StateMessage"},
		},
		{
			name: "a field of an optional message",
			path: []*sdkgo.Field{runState, lifeCycle},
			want: ModularPathJSON{Head: "r.State", Value: "string(r.State.LifeCycleState)"},
		},
		{
			name: "an optional string of an optional message",
			path: []*sdkgo.Field{runState, str("StateMessage")},
			want: ModularPathJSON{
				Head:   "r.State",
				Guards: []string{"r.State.StateMessage"},
				Value:  "*r.State.StateMessage",
			},
		},
		{
			name: "a field of a message held by value",
			path: []*sdkgo.Field{inline, str("Message")},
			want: ModularPathJSON{Guards: []string{"r.Status.Message"}, Value: "*r.Status.Message"},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, waitPathJSON(tc.path))
		})
	}
}

// TestWaitJSONGuardsTheStateOfAnOptionalMessage checks that a state inside an optional
// message reads as no state while the message is unset.
func TestWaitJSONGuardsTheStateOfAnOptionalMessage(t *testing.T) {
	p := waitPlanner()
	w := startWidgetWait(p)
	w.Status = []*sdkgo.Field{
		{Go: "Status", Pointer: true, Type: sdkgo.JSONTypeObject, Ref: "s"},
		{Go: "State", Type: sdkgo.JSONTypeString, Enum: "widgets/v1.State"},
	}
	w.Message = nil
	w.Failure = nil
	imports, err := newServiceImports(serviceTemplate(), testService())
	require.NoError(t, err)
	got := waitJSON(w, "startReq", imports)
	assert.Equal(t, ModularPathJSON{
		Guards: []string{"r.Status"},
		Value:  "string(r.Status.State)",
	}, got.State)
	assert.Nil(t, got.Message)
	assert.Empty(t, got.Failure)
	assert.Equal(t, `[]string{"RUNNING"}`, got.Success)
}

func TestStringsLiteral(t *testing.T) {
	assert.Empty(t, stringsLiteral(nil))
	assert.Equal(t, `[]string{"TERMINATED", "SKIPPED"}`,
		stringsLiteral([]string{"TERMINATED", "SKIPPED"}))
}
