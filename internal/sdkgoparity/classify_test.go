package sdkgoparity

import (
	"reflect"
	"slices"
	"strings"
)

// category is a kind of difference with one root cause and one fix. The paths are as of the
// Universe and sdk-go revisions that REPORT.md names.
type category struct {
	id        string
	title     string
	rootCause string
	fix       string
	// cause and remedy are the short root cause and fix of each known-differences entry.
	// "gomod/" stands for deco/genkit/rendering/gomod/ and "core/" for sdk-go's core module.
	cause  string
	remedy string
}

var categories = []*category{
	{
		id:        "body-key-order",
		title:     "Request body keys in another order",
		rootCause: "The classic SDK writes a struct's fields in the order of their Go names, because its generator sorts them (`pascalNameSort` in `deco/genkit/rendering/code/entity.go`, `Entity.Fields`). sdk-go writes the wire struct's fields in proto declaration order (`twinFields` in `deco/genkit/rendering/gomod/wire.go`).",
		fix:       "genkit: have `deco/genkit/rendering/gomod/wire.go` write wire fields in the classic order, or the owner accepts the order, since the JSON is the same.",
		cause:     "classic sorts fields by Go name, sdk-go keeps proto order (gomod/wire.go)",
		remedy:    "genkit: write wire fields in the classic order",
	},
	{
		id:        "output-key-order",
		title:     "`-o json` keys in another order",
		rootCause: "The same field order as in requests: the classic types' fields are sorted by Go name (`deco/genkit/rendering/code/entity.go`, `Entity.Fields`), and sdk-go's `MarshalJSON` writes the wire struct in proto declaration order (`twinFields` in `deco/genkit/rendering/gomod/wire.go`). The CLI prints these bytes for `-o json`.",
		fix:       "genkit: order the wire fields of `deco/genkit/rendering/gomod/wire.go` as the classic types do, or the CLI renders modular responses with sorted keys. The contract needs the same bytes, so this blocks every command that prints JSON.",
		cause:     "classic sorts fields by Go name, sdk-go keeps proto order (gomod/wire.go)",
		remedy:    "genkit: write wire fields in the classic order",
	},
	{
		id:        "path-param-in-body",
		title:     "Path parameters repeated in the body",
		rootCause: "For an HTTP rule with `body: \"*\"`, sdk-go marshals the whole wire request as the body (`json.Marshal(wireReq)` in the method template of `deco/genkit/rendering/gomod/method.go`), and the wire struct holds the fields bound to the path as regular fields (`deco/genkit/rendering/gomod/wire.go`). google.api.http leaves path-bound fields out of a `*` body, as the classic SDK does, whose path fields are `json:\"-\"`.",
		fix:       "genkit: leave the path-bound fields out of the body that `deco/genkit/rendering/gomod/method.go` sends for `body: \"*\"`.",
		cause:     "sdk-go sends path-bound fields in a * body (gomod/method.go)",
		remedy:    "genkit: leave path-bound fields out of a * body",
	},
	{
		id:        "empty-body",
		title:     "A body where the classic SDK sends none",
		rootCause: "The OpenAPI operation has no request body, so the classic SDK sends no body and no `Content-Type`. The proto's HTTP rule has `body: \"*\"`, so sdk-go always sends the wire request, `{}` when it holds nothing, with `Content-Type: application/json` (`deco/genkit/rendering/gomod/method.go`).",
		fix:       "genkit: send no body for `body: \"*\"` when the request has no field left after the path-bound ones, as the fix of path parameters in bodies does.",
		cause:     "OpenAPI has no body, the proto rule has body * (gomod/method.go)",
		remedy:    "genkit: send no body when nothing is left",
	},
	{
		id:        "content-length",
		title:     "`Content-Length` that follows a body difference",
		rootCause: "Go's `net/http` client writes `Content-Length` from the length of the body, and the body of the same request differs, as its other entries say.",
		fix:       "Fixed by the fix of the body difference.",
		cause:     "the body of the same request differs",
		remedy:    "fixed with the body difference",
	},
	{
		id:        "account-id-from-body",
		title:     "Account ID in the path taken from the body",
		rootCause: "sdk-go binds `{account_id}` to the request's own `account_id`, or here the body message's, when it is set, and to the client's account ID only otherwise (`accountID := c.accountID` in `deco/genkit/rendering/gomod/method.go`). The classic SDK always puts the config's account ID in the path (`a.client.ConfiguredAccountID()` in `deco/genkit/rendering/gobeta/templates/packages/utils.go.tmpl`).",
		fix:       "CLI: the modular path sets no `account_id` in the request from `--json` input, or genkit binds an account-level `{account_id}` only to the client's account ID.",
		cause:     "sdk-go puts the request's account_id in the path (gomod/method.go)",
		remedy:    "CLI or genkit: use the client's account ID",
	},
	{
		id:        "query-space-encoding",
		title:     "Spaces in the query as `+`",
		rootCause: "The classic SDK escapes query keys and values with `url.QueryEscape` and turns `+` into `%20` (`makeQueryString` in `deco/oss/repos/databricks-sdk-go/httpclient/request.go`). sdk-go uses `url.Values.Encode`, which writes a space as `+` (`baseURL.RawQuery = queryParams.Encode()` in `deco/genkit/rendering/gomod/method.go`).",
		fix:       "genkit: encode the query as the classic SDK does, with `%20` for a space.",
		cause:     "classic writes a space as %20, sdk-go as + (gomod/method.go)",
		remedy:    "genkit: encode the query as the classic SDK",
	},
	{
		id:        "pagination-user-agent",
		title:     "No `sdk-feature/pagination` User-Agent segment",
		rootCause: "The classic SDK adds `sdk-feature/pagination` to the User-Agent of each page request that its iterators send (`useragent.InContext(ctx, \"sdk-feature\", \"pagination\")` in `deco/genkit/rendering/gobeta/templates/packages/impl.go.tmpl`). sdk-go's page methods and iterators add no segment.",
		fix:       "CLI: the modular call path of a paginated command adds the segment to the context with `useragent.InContext`, which the classic client that sends the request reads.",
		cause:     "classic iterators add sdk-feature/pagination (classic service/*/impl.go)",
		remedy:    "CLI: add the segment to modular paginated calls",
	},
	{
		id:        "scim-start-index",
		title:     "SCIM `startIndex` that the classic iterator overrides",
		rootCause: "The classic SCIM iterators set `startIndex` to 1 for the first page, whatever the request holds (`request.StartIndex = 1` in `deco/oss/repos/databricks-sdk-go/service/iam/ext_impl.go`). sdk-go sends the request's value.",
		fix:       "CLI: the modular path of the SCIM list commands starts at 1, as the classic SDK does, or the owner accepts that `--start-index` now works.",
		cause:     "classic SCIM iterators start at 1 (classic service/iam/ext_impl.go)",
		remedy:    "CLI: start modular SCIM lists at 1, or accept",
	},
	{
		id:        "response-body-array",
		title:     "A list response printed as an object",
		rootCause: "These APIs return a bare JSON array. The classic SDK returns it as a slice, which `-o json` prints as an array. The proto names the array with the HTTP rule's `response_body`, so sdk-go's client decodes it into the list field of the response message (`ResponseBodyFromWireConversion` in `deco/genkit/rendering/gomod/method.go`) and returns the message, which prints as an object.",
		fix:       "genkit and CLI: climod's `methods` gives the `response_body` field (`deco/genkit/rendering/climod/clijson.go`), and the modular path prints that field.",
		cause:     "sdk-go returns a bare array in the response_body field (gomod/method.go)",
		remedy:    "genkit and CLI: print the response_body field",
	},
	{
		id:        "empty-message-in-query",
		title:     "An empty message in the query",
		rootCause: "The classic SDK writes a query key for a set message even when it has no fields (`makeQueryString` in `deco/oss/repos/databricks-sdk-go/httpclient/request.go`). sdk-go flattens a message into one key per field, so an empty one writes none (`flattenQueryValue` in the `genhelper.go` that `deco/genkit/rendering/gomod/genhelper.go` writes).",
		fix:       "Accept: the message holds nothing to send.",
		cause:     "classic writes a key for an empty message (classic httpclient/request.go)",
		remedy:    "accept",
	},
	{
		id:        "request-field-missing-in-sdk-go",
		title:     "Request fields that sdk-go doesn't have",
		rootCause: "The public proto's sdk-go view (`public_proto_sdk_go` in `deco/public_proto/BUILD.bazel`), which genkit generates sdk-go and climod from, has no such field in the request message: `lakeview/v1.DashboardCreate` has no `etag`, `clusters/v2.ListClustersRequest` has no `filter_by` or `sort_by`. The classic SDK is generated from the OpenAPI spec (`//openapi:all-internal.json`), which has them. sdk-go's `UnmarshalJSON` drops a field it doesn't know, so the request goes out without it.",
		fix:       "Universe: add the fields to the public proto, or keep the commands that set them `classic-only` in `.codegen/sdk-go-coverage.txt`.",
		cause:     "the public proto's sdk-go view lacks the field",
		remedy:    "Universe: add it to the proto, or keep classic-only",
	},
	{
		id:        "response-field-missing-in-sdk-go",
		title:     "Response fields that sdk-go doesn't have",
		rootCause: "The public proto's sdk-go view (`public_proto_sdk_go` in `deco/public_proto/BUILD.bazel`) has no such field in the response message, such as `cluster_source` of `clusters/v2.ClusterInfo` or `script` of a global init script, while the OpenAPI spec of the classic SDK (`//openapi:all-internal.json`) has it. sdk-go drops the field on decode, and `-o json` doesn't print it.",
		fix:       "Universe: add the fields to the public proto, or keep the commands that print them `classic-only`.",
		cause:     "the public proto's sdk-go view lacks the field",
		remedy:    "Universe: add it to the proto, or keep classic-only",
	},
	{
		id:        "response-field-missing-in-classic",
		title:     "Response fields that only sdk-go has",
		rootCause: "The public proto has fields that the OpenAPI spec of the classic SDK (`//openapi:all-internal.json`) leaves out, such as `secret` of a listed service principal secret, so the classic types drop them on decode (`deco/genkit/rendering/gobeta` generates the types from that spec) and only sdk-go prints them.",
		fix:       "Universe: add the fields to the OpenAPI spec, or the owner accepts that modular output prints more fields.",
		cause:     "the classic SDK's OpenAPI spec lacks the field",
		remedy:    "Universe: add it to OpenAPI, or accept",
	},
	{
		id:        "oneof-request",
		title:     "Input that sets two members of a oneof",
		rootCause: "OpenAPI flattens a oneof into plain fields, so a classic request can set several of its members. sdk-go holds a oneof in one interface field, and its `UnmarshalJSON` rejects JSON that sets more than one member (`multiple oneof members set` in `deco/genkit/rendering/gomod/oneof_wire.go`).",
		fix:       "CLI: report the conflict before the request as a usage error that names both fields, or the owner accepts it, since the API rejects such a request too.",
		cause:     "sdk-go rejects two members of a oneof (gomod/oneof_wire.go)",
		remedy:    "CLI: reject the input early, or accept",
	},
	{
		id:        "oneof-response",
		title:     "Responses that set two members of a oneof",
		rootCause: "sdk-go's decoding rejects a response that sets more than one member of a oneof (`deco/genkit/rendering/gomod/oneof_wire.go`). The classic SDK decodes every member.",
		fix:       "Accept: the API never sets two members of a oneof. If a server does, sdk-go fails the command where the classic SDK printed it, so genkit could keep the last member instead.",
		cause:     "sdk-go rejects two members of a oneof (gomod/oneof_wire.go)",
		remedy:    "accept: the API sets one member",
	},
	{
		id:        "field-mask-oneof-group",
		title:     "Field masks that name a oneof",
		rootCause: "sdk-go's field mask check accepts only a oneof's member paths, not the oneof's own name (`findFieldMaskOneofField` in `deco/oss/repos/sdk-go/core/types/fieldmask_validation.go`), and the `fieldmask_oneof` tag that genkit writes holds the oneof's Go name (`deco/genkit/rendering/gomod/message.go`). The classic SDK sends any path. The Postgres API requires `spec.expiration` and `spec.suspension` in `update_mask`, as databricks/cli#7070 reported.",
		fix:       "sdk-go and genkit: accept a oneof's proto name as a field mask path, from a tag that genkit writes with that name.",
		cause:     "sdk-go's field mask check rejects a oneof's name (core/types/fieldmask_validation.go)",
		remedy:    "sdk-go and genkit: accept a oneof's name",
	},
	{
		id:        "duration-format",
		title:     "Durations written with three fractional digits",
		rootCause: "The classic SDK types these fields as plain strings and sends the input's text, such as `3.5s`. sdk-go parses them into `types.Duration`, whose `MarshalJSON` writes zero, three, six or nine fractional digits, `3.500s` (`deco/oss/repos/sdk-go/core/types/duration.go`).",
		fix:       "Accept: both are the same ProtoJSON duration, which the server parses alike.",
		cause:     "sdk-go's types.Duration writes three digits (core/types/duration.go)",
		remedy:    "accept: the same duration",
	},
	{
		id:        "waiter-no-response",
		title:     "`--no-wait` has no response to print",
		rootCause: "A classic waiter keeps the method's response in `Response`, which a generated command prints with `--no-wait` (`internal/cligen/templates/service.go.tmpl`). sdk-go's waiter keeps only the ID it polls with (`deco/genkit/rendering/gomod/waiter.go`).",
		fix:       "genkit: keep the method's response on the waiter in `deco/genkit/rendering/gomod/waiter.go`, so the modular path can print it.",
		cause:     "sdk-go's waiter keeps only its poll ID (gomod/waiter.go)",
		remedy:    "genkit: keep the response on the waiter",
	},
	{
		id:        "pagination-missing-in-sdk-go",
		title:     "Items in the classic SDK, a message in sdk-go",
		rootCause: "The classic SDK returns an iterator over the list field of these responses, because the OpenAPI spec gives them pagination, with page tokens or without (`Method.Pagination` in `deco/genkit/rendering/code/method.go`), and the CLI prints the items as a JSON array. The proto methods have no pagination, so climod's `methods` gives no `pagination`, and sdk-go returns the response message, which prints as an object.",
		fix:       "Universe: give the proto methods pagination where the API pages, or genkit and the CLI: climod names the list field and the modular path prints its items, as for a `response_body` list.",
		cause:     "classic iterates the list field (OpenAPI pagination); the proto has no pagination",
		remedy:    "Universe: give the proto method pagination, or print the list field's items",
	},
}

func categoryByID(id string) *category {
	for _, c := range categories {
		if c.id == id {
			return c
		}
	}
	panic("unknown category " + id)
}

// classifyContext is what the classifier knows about the method of a difference.
type classifyContext struct {
	mod    *climodSpec
	method *climodMethod
	// classicType is the classic type that a response was decoded into.
	classicType reflect.Type
	// schema is the climod schema of the sdk-go type that a response was decoded into.
	schema string
}

// classify splits a difference into the parts that each have one category. It returns no
// category for a difference that no category explains.
func classify(c classifyContext, caseName string, d partDiff) []classified {
	one := func(id string) []classified { return []classified{{diff: d, category: categoryByID(id)}} }
	switch {
	case d.kind == "order" && d.part == "body":
		return one("body-key-order")
	case d.kind == "order" && d.part == "json":
		return one("output-key-order")
	case d.part == "header:Content-Length":
		return one("content-length")
	case d.part == "header:Content-Type" || d.kind == "presence":
		if strings.Contains(d.detail, `sdk-go "{}"`) || d.part == "header:Content-Type" {
			return one("empty-body")
		}
		return one("path-param-in-body")
	case d.part == "query" && d.kind == "encoding" && strings.Contains(d.detail, "%20") && strings.Contains(d.detail, "+"):
		return one("query-space-encoding")
	case d.part == "user-agent" && strings.Contains(d.detail, "sdk-feature/pagination"):
		return one("pagination-user-agent")
	case d.part == "query" && d.kind == "changes" && slices.Equal(d.paths, []string{"startIndex"}):
		return one("scim-start-index")
	case d.part == "path" && strings.Contains(d.detail, "account_id"):
		return one("account-id-from-body")
	case strings.Contains(d.detail, "multiple oneof members set"):
		if d.part == "input" {
			return one("oneof-request")
		}
		return one("oneof-response")
	case d.part == "input" && caseName == caseRequestOneofGroup && strings.Contains(d.detail, "invalid field mask path"):
		return one("field-mask-oneof-group")
	case d.kind == "changes" && isDurationChange(d.detail):
		return one("duration-format")
	case d.kind == "no-wait":
		return one("waiter-no-response")
	case d.kind == "list-in-message":
		return one("response-body-array")
	case d.kind == "items-in-message":
		return one("pagination-missing-in-sdk-go")
	case d.part == "body" && d.kind == "adds":
		return splitPaths(d, func(path string) string {
			if isPathParamInBody(c.method, path) {
				return "path-param-in-body"
			}
			return ""
		})
	case (d.part == "body" || d.part == "query") && d.kind == "drops":
		root := c.method.Request
		if d.part == "body" && c.method.Body != "" && c.method.Body != "*" {
			if f := c.mod.Schemas[c.method.Request].Fields[c.method.Body]; f != nil {
				root = f.Ref
			}
		}
		return splitPaths(d, func(path string) string {
			if !schemaHasPath(c.mod, root, path) {
				return "request-field-missing-in-sdk-go"
			}
			if d.part == "query" && isEmptyMessage(c.mod, root, path) {
				return "empty-message-in-query"
			}
			return ""
		})
	case d.part == "json" && d.kind == "drops":
		return splitPaths(d, func(path string) string {
			if !schemaHasPath(c.mod, c.schema, path) {
				return "response-field-missing-in-sdk-go"
			}
			return ""
		})
	case d.part == "json" && d.kind == "adds":
		return splitPaths(d, func(path string) string {
			if !classicHasPath(c.classicType, path) {
				return "response-field-missing-in-classic"
			}
			return ""
		})
	}
	return []classified{{diff: d}}
}

type classified struct {
	diff     partDiff
	category *category
}

// splitPaths splits a difference at several paths into one difference per category that
// categoryOf gives its paths.
func splitPaths(d partDiff, categoryOf func(path string) string) []classified {
	byCategory := map[string][]string{}
	for _, path := range d.paths {
		id := categoryOf(path)
		byCategory[id] = append(byCategory[id], path)
	}
	var out []classified
	for _, id := range sortedKeys(byCategory) {
		paths := byCategory[id]
		part := d
		part.paths = paths
		verb := "sdk-go adds "
		if d.kind == "drops" {
			verb = "sdk-go leaves out "
		}
		part.detail = verb + strings.Join(paths, ", ")
		c := classified{diff: part}
		if id != "" {
			c.category = categoryByID(id)
		}
		out = append(out, c)
	}
	return out
}

// isDurationChange reports whether every change of a difference is a duration written with
// other fractional digits.
func isDurationChange(detail string) bool {
	for change := range strings.SplitSeq(detail, "; ") {
		if !strings.Contains(change, `classic "`+durationValue+`", sdk-go "3.500s"`) {
			return false
		}
	}
	return true
}

// isPathParamInBody reports whether a JSON path of the body is a path parameter of m.
func isPathParamInBody(m *climodMethod, path string) bool {
	path = strings.TrimPrefix(path, ".")
	for _, param := range m.PathParams {
		if m.Body != "" && m.Body != "*" {
			param = strings.TrimPrefix(param, m.Body+".")
		}
		if param == path {
			return true
		}
	}
	return false
}

// jsonPathSegments splits a JSON path such as ".a.b[*].c" into its field names.
func jsonPathSegments(path string) []string {
	var segments []string
	for segment := range strings.SplitSeq(strings.ReplaceAll(path, "[*]", ""), ".") {
		if segment != "" {
			segments = append(segments, segment)
		}
	}
	return segments
}

// schemaHasPath reports whether the climod schema root has a field at a JSON path.
func schemaHasPath(mod *climodSpec, root, path string) bool {
	segments := jsonPathSegments(path)
	key := root
	for i := 0; i < len(segments); i++ {
		schema := mod.Schemas[key]
		if schema == nil {
			return false
		}
		f := schema.Fields[segments[i]]
		if f == nil {
			return false
		}
		if f.Type == "map" {
			i++ // The next segment is a map key.
		}
		if f.Ref == "" {
			return true
		}
		key = f.Ref
	}
	return true
}

// classicHasPath reports whether the classic type t has a field at a JSON path.
func classicHasPath(t reflect.Type, path string) bool {
	segments := jsonPathSegments(path)
	for i := 0; i < len(segments); i++ {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return t.Kind() == reflect.Interface || t.Kind() == reflect.Map
		}
		found := false
		for field := range t.Fields() {
			if jsonName(field) == segments[i] {
				t = field.Type
				found = true
				break
			}
		}
		if !found {
			return false
		}
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() == reflect.Map {
			t = t.Elem()
			i++ // The next segment is a map key.
		}
	}
	return true
}

// isEmptyMessage reports whether the field at a JSON path of root is a message without fields.
func isEmptyMessage(mod *climodSpec, root, path string) bool {
	segments := jsonPathSegments(path)
	if len(segments) != 1 {
		return false
	}
	f := mod.Schemas[root].Fields[segments[0]]
	if f == nil || f.Ref == "" {
		return false
	}
	schema := mod.Schemas[f.Ref]
	return schema != nil && len(schema.Fields) == 0
}
