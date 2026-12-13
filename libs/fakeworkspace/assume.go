package fakeworkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/testserver"
)

// assumptionKey is an assumed object a session has already reported.
type assumptionKey struct {
	session    *Session
	kind, name string
}

// reportedAssumptions keeps a command from reporting one object twice, e.g. for two lookup
// variables that name the same warehouse.
var reportedAssumptions sync.Map

// Assume makes sure the built-in fake behind s has an object of kind called name, which the
// bundle expects to exist without defining it. When the object is one the fake assumed,
// now or in an earlier command, it prints Assumption to stderr, once per command.
//
// It does nothing for another fake, for none, or for a kind the built-in fake cannot make:
// the caller's own lookup then fails as it would without it.
func Assume(ctx context.Context, s *Session, kind, name string) error {
	ws := InternalWorkspace(s)
	if ws == nil {
		return nil
	}
	id, assumed, err := ws.Assume(kind, name)
	if errors.Is(err, testserver.ErrCannotAssume) {
		return nil
	}
	if err != nil {
		return err
	}
	if !assumed {
		return nil
	}
	log.Debugf(ctx, "fake workspace: assumed %s %q has ID %s", kind, name, id)
	if _, seen := reportedAssumptions.LoadOrStore(assumptionKey{s, kind, name}, true); seen {
		return nil
	}
	if cmdio.HasIO(ctx) {
		cmdio.LogString(ctx, Assumption(kind, name))
	} else {
		fmt.Fprintln(os.Stderr, Assumption(kind, name))
	}
	return nil
}

// Assumption is the line a command prints for an object the fake assumes exists. It is the
// same on every command, so that each command's output says what it relied on.
func Assumption(kind, name string) string {
	return fmt.Sprintf("Assuming %s %q exists in the fake workspace", strings.ReplaceAll(kind, "_", " "), name)
}
