package configs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/libs/retry"
)

func init() {
	invariant.RegisterConfigHooks("volume_path_job_ref.yml.tmpl", invariant.ConfigHooks{Init: volumePathJobRefInit, Cleanup: volumePathJobRefCleanup})
}

// The volume is named after a job id, which carries no marker, so it goes in a schema whose name
// does: on cloud the schema sweep removes a leftover volume with it. The schema must exist before
// the deploy, as create-volume validates it.
func volumePathJobRefInit(v invariant.Variant) {
	v.MustCLI("schemas", "create", "vol_inv_"+v.UniqueName(), "main", "-o", "json")
}

// schemaGoneTimeout bounds how long the cleanup deletes the schema and checks that it is gone.
const schemaGoneTimeout = 5 * time.Minute

// The cleanup hook runs after the reference, after each subtest's sweep and at the end. Without a
// batch sweep nothing else would notice a schema left behind, so the test fails unless a list that
// succeeds shows the schema gone. A failed lookup, such as a 503, proves nothing: the hook deletes
// and lists again until schemaGoneTimeout. Through the -clipath binary a failed get has no error
// code to tell a missing schema from any other failure, so the proof is a list.
func volumePathJobRefCleanup(v invariant.Variant) {
	name := "vol_inv_" + v.UniqueName()
	// The variant's context has its environment, which can put the wait on the fake clock. The test
	// may already be done, which cancels it.
	ctx, deadline := retry.StartDeadline(context.WithoutCancel(v.Context()), schemaGoneTimeout)
	for {
		// The last delete's output says why a schema that stays was kept.
		_, deleteStderr, _ := v.RunCLI("schemas", "delete", "main."+name, "--force")
		err := schemaListedWithout(v, name)
		if err == nil {
			return
		}
		if deadline.Passed() {
			v.T().Errorf("schema main.%s may still be there after %s: %s\nlast delete:\n%s", name, schemaGoneTimeout, err, deleteStderr)
			return
		}
		_ = retry.Sleep(ctx, 10*time.Second)
	}
}

// schemaListedWithout returns nil if a list of main's schemas succeeds and lacks name.
func schemaListedWithout(v invariant.Variant, name string) error {
	stdout, stderr, err := v.RunCLI("schemas", "list", "main", "-o", "json")
	if err != nil {
		return fmt.Errorf("list failed: %w\n%s", err, stderr)
	}
	var schemas []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(stdout), &schemas); err != nil {
		return fmt.Errorf("list output: %w", err)
	}
	for _, s := range schemas {
		if strings.EqualFold(s.Name, name) {
			return errors.New("the list still has it")
		}
	}
	return nil
}
