package main

import "slices"

// This file holds the choices that service.go.tmpl makes about each command: whether it
// has one, whether it takes --json, which request fields its flags set, whether it
// prompts for a name and what the prompt fills in. The template and the sdk-go join
// (sdkgo.go) both call these, so the join plans the command that the template renders.

// HasCommand reports whether service.go.tmpl generates a command for m.
func (m *MethodJSON) HasCommand() bool {
	return !slices.Contains([]string{"put-secret", "upload-file"}, m.KebabName())
}

// HasJSONFlag reports whether m's command has a --json flag that sets its request body.
func (m *MethodJSON) HasJSONFlag() bool {
	return m.CanUseJson && m.flagRequest() != nil && m.KebabName() != "http-request"
}

// HasNamePrompt reports whether command m of s prompts for its one positional argument,
// when it is missing, with the names that the list method of s returns.
func (s *ServiceJSON) HasNamePrompt(m *MethodJSON) bool {
	noPrompt := m.IsCrudCreate || slices.Contains([]string{
		"workspace get-status",
		"provider-exchanges get",
		"provider-exchanges delete",
		"provider-exchanges delete-listing-from-exchange",
		"provider-exchanges list-exchanges-for-listing",
		"provider-exchanges list-listings-for-exchange",
		"storage-credentials get",
	}, s.KebabName()+" "+m.KebabName())
	request := m.flagRequest()
	singleArg := m.HasRequiredPositionalArguments && request != nil &&
		len(m.RequiredPositionalArguments) == 1 && len(request.RequiredFields) == 1
	namedIDMap := s.List != nil && s.List.NamedIdMap != nil && m.PascalName() != "List"
	return !noPrompt && singleArg && namedIDMap
}

// PromptFillsName reports whether the name prompt of command m of s fills m's argument
// with the picked name instead of its id. It does when the argument is a string named
// as the item's own name field while the id is an int64, as the path of a workspace
// object is beside its object_id. Any other argument takes the id, since the names alone
// can't tell: the name argument of functions get takes the full_name id.
func (s *ServiceJSON) PromptFillsName(m *MethodJSON) bool {
	if !s.HasNamePrompt(m) {
		return false
	}
	arg := m.RequiredPositionalArguments[0]
	return s.List.IDGoType == "int64" && arg.Entity.IsString &&
		slices.Equal(s.List.NamedIDFields.NamePath, []string{arg.Name})
}

// FieldFlag is what service.go.tmpl renders for an optional request field among a
// command's flags: a flag that sets the field, or a TODO comment when no flag can.
type FieldFlag struct {
	Field *FieldJSON

	// Name is the flag's name, or "" for a TODO comment, whose text Todo is.
	Name string
	Todo string

	// Param reports that the flag is a string that the command parses into the field, as
	// for a timestamp.
	Param bool

	// Hidden reports that help leaves the flag out.
	Hidden bool

	// Usage is the help text of a pagination flag, or "" for its field's summary.
	Usage string
}

// clusterEvents is the path of the method whose pagination flags are those of genkit's
// cli_v0.
const clusterEvents = "/api/2.1/clusters/events"

// FieldFlags returns what service.go.tmpl renders for each optional field of m's request
// before its --limit flag, in order. PaginationFlags gives the pagination fields' flags.
func (m *MethodJSON) FieldFlags() []FieldFlag {
	if m.flagRequest() == nil || m.IsJsonOnly {
		return nil
	}
	hasPageSize := slices.ContainsFunc(m.AllFields, func(f *FieldJSON) bool {
		return !f.Required && f.KebabName() == "page-size"
	})
	var out []FieldFlag
	for _, f := range m.AllFields {
		if f.Required {
			continue
		}
		e := f.Entity
		switch {
		case m.Pagination != nil && m.isPaginationField(f):
		case m.Pagination != nil && f.KebabName() == "limit":
			// A field named limit that isn't the API's pagination limit, as in jobs list,
			// would collide with --limit, which caps the results, so it sets the hidden
			// --page-size, unless a page_size field already does.
			if !hasPageSize {
				out = append(out, FieldFlag{Field: f, Name: "page-size", Hidden: true})
			}
		case e.IsObject:
			if f != m.RequestBodyField {
				out = append(out, FieldFlag{Field: f, Todo: "complex arg"})
			}
		case e.IsAny:
			out = append(out, FieldFlag{Field: f, Todo: "any"})
		case e.ArrayValue != nil:
			out = append(out, FieldFlag{Field: f, Todo: "array"})
		case e.MapValue != nil:
			out = append(out, FieldFlag{Field: f, Todo: "map via StringToStringVar"})
		case f.IsComputed, f.IsOutputOnly:
		case e.IsDuration || e.IsTimestamp || e.IsFieldMask:
			out = append(out, FieldFlag{Field: f, Name: f.KebabName(), Param: true})
		default:
			out = append(out, FieldFlag{Field: f, Name: f.KebabName()})
		}
	}
	return out
}

// PaginationFlags returns the hidden flags that service.go.tmpl gives the pagination
// fields of m's request after its --limit flag, in order.
func (m *MethodJSON) PaginationFlags() []FieldFlag {
	pg := m.Pagination
	if pg == nil {
		return nil
	}
	var out []FieldFlag
	if m.Path == clusterEvents {
		// cli.json pages clusters events by page_token, which FieldFlags gives a visible
		// flag, while cli_v0 paged them by offset and limit, so --offset stays hidden.
		for _, f := range m.AllFields {
			if f.Name == "offset" {
				out = append(out, paginationFlag(f, ""))
			}
		}
	} else if pg.Token != nil && pg.Token.PollField != nil {
		out = append(out, paginationFlag(pg.Token.PollField, "Pagination token."))
	}
	if pg.Offset != nil {
		out = append(out, paginationFlag(pg.Offset, ""))
	}
	// A limit field named limit has no flag, since --limit caps the results.
	if pg.Limit != nil && pg.Limit.KebabName() != "limit" {
		out = append(out, paginationFlag(pg.Limit, "Number of results per API page."))
	}
	if pg.MaxResults != nil {
		out = append(out, paginationFlag(pg.MaxResults, ""))
	}
	return out
}

func paginationFlag(f *FieldJSON, usage string) FieldFlag {
	return FieldFlag{Field: f, Name: f.KebabName(), Hidden: true, Usage: usage}
}

// isPaginationField reports whether f is a field of paginated method m that
// PaginationFlags gives a flag, or that has none.
func (m *MethodJSON) isPaginationField(f *FieldJSON) bool {
	pg := m.Pagination
	isToken := pg.Token != nil && pg.Token.PollField != nil &&
		f.Name == pg.Token.PollField.Name
	return isToken && m.Path != clusterEvents ||
		pg.Offset != nil && f.Name == pg.Offset.Name ||
		pg.Limit != nil && f.Name == pg.Limit.Name ||
		pg.MaxResults != nil && f.Name == pg.MaxResults.Name ||
		m.Path == clusterEvents && (f.Name == "offset" || f.Name == "limit")
}

// flagRequest returns the message that service.go.tmpl calls $request: that of m's
// request body field, or else m's request.
func (m *MethodJSON) flagRequest() *EntityJSON {
	if m.RequestBodyField != nil {
		return m.RequestBodyField.Entity
	}
	return m.Request
}
