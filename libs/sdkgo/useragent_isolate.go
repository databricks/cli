package sdkgo

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/databricks/databricks-sdk-go/useragent"
)

type keyCaptureCtx struct {
	onValue func(any)
}

func (*keyCaptureCtx) Deadline() (time.Time, bool) { return time.Time{}, false }
func (*keyCaptureCtx) Done() <-chan struct{}       { return nil }
func (*keyCaptureCtx) Err() error                  { return nil }
func (c *keyCaptureCtx) Value(key any) any {
	c.onValue(key)
	return nil
}

var sdkUserAgentKeyOnce = sync.OnceValue(func() any {
	var captured any
	probe := &keyCaptureCtx{
		onValue: func(k any) { captured = k },
	}
	_ = useragent.InContext(probe, "k", "v")
	return captured
})

// IsolateUserAgent wraps ctx so any databricks-sdk-go useragent slice stored
// on ctx is clipped to cap == len. That prevents concurrent goroutines (such as
// dagrun workers) calling useragent.InContext on a shared ctx from racing on
// spare slice capacity.
func IsolateUserAgent(ctx context.Context) context.Context {
	uaKey := sdkUserAgentKeyOnce()
	if uaKey == nil {
		return ctx
	}
	val := ctx.Value(uaKey)
	if val == nil {
		return ctx
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() != reflect.Slice || rv.Cap() <= rv.Len() {
		return ctx
	}
	fresh := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
	reflect.Copy(fresh, rv)
	return &isolatedUserAgentContext{
		Context: ctx,
		uaKey:   uaKey,
		val:     fresh.Interface(),
	}
}

type isolatedUserAgentContext struct {
	context.Context
	uaKey any
	val   any
}

func (c *isolatedUserAgentContext) Value(key any) any {
	if key == c.uaKey {
		return c.val
	}
	return c.Context.Value(key)
}
