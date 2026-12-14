package sdkgo

import (
	"context"
	"fmt"
	"iter"

	"github.com/databricks/databricks-sdk-go/useragent"
)

// Page returns the items that items reads from resp, the response of a list method of
// sdk-go that has no iterator, as such an iterator yields them, or yields err alone when
// the call failed.
func Page[R, T any](resp *R, err error, items func(*R) []T) iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		if err != nil {
			yield(nil, err)
			return
		}
		list := items(resp)
		for i := range list {
			if !yield(&list[i], nil) {
				return
			}
		}
	}
}

// WithPaginationUserAgent returns ctx with the User-Agent segment sdk-feature/pagination,
// which the classic SDK adds to every request of its list methods, so that a list
// command on sdk-go sends the same User-Agent.
func WithPaginationUserAgent(ctx context.Context) context.Context {
	return useragent.InContext(ctx, "sdk-feature", "pagination")
}

// SCIMFirstPage sets the startIndex and count of a SCIM list request to those of the
// first page that the classic SDK's List of a SCIM service requests: startIndex 1, which
// ignores the one the command set, and a count of 10000 when count is unset or 0.
// sdk-go's iterator sends the request as it is and sets startIndex only for the next
// page.
func SCIMFirstPage(startIndex, count **int64) {
	*startIndex = new(int64(1))
	if *count == nil || **count == 0 {
		*count = new(int64(10000))
	}
}

// NameToIDMap returns the map from the name to the id of each item that list yields,
// which a command's prompt selects from, as the classic SDK's <Item>NameTo<Id>Map methods
// build it: list's requests carry the same User-Agent segment, a missing name or id reads
// as "", and two items with one name are an error that names nameField, the name's Go
// field.
func NameToIDMap[T any](
	ctx context.Context,
	list func(context.Context) iter.Seq2[*T, error],
	name, id func(*T) *string,
	nameField string,
) (map[string]string, error) {
	ctx = useragent.InContext(ctx, "sdk-feature", "name-to-id")
	mapping := map[string]string{}
	for item, err := range list(ctx) {
		if err != nil {
			return nil, err
		}
		key := stringValue(name(item))
		if _, duplicate := mapping[key]; duplicate {
			return nil, fmt.Errorf("duplicate .%s: %s", nameField, key)
		}
		mapping[key] = stringValue(id(item))
	}
	return mapping, nil
}

func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
