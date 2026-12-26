package invariant

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	crashUpload    = testserver.RecordedRequest{Method: "POST", Path: "/api/2.0/workspace-files/import-file/Users/u/.bundle/abc/default/files/a.py"}
	crashJobCreate = testserver.RecordedRequest{Method: "POST", Path: "/api/2.2/jobs/create", Resource: job, Body: []byte(`{}`)}
	jobWAL         = `{"k":"resources.jobs.foo","v":{"__id__":"123"}}` + "\n"
)

// TestNearestEvent drives crashInterceptor as the testserver does, with the WAL a deploy would
// write, and checks the cut each kill is named by.
func TestNearestEvent(t *testing.T) {
	const jobWrite = "jobs.foo/write-jobs-create"
	tests := []struct {
		name string
		c    crashCase
		// steps run in order: "sent <write>", "applied <write>", "wal", "wal-remove", "kill".
		steps []string
		want  string
	}{
		{name: "nothing applied", c: crashCase{kind: KillRandomTime}, steps: []string{"kill"}, want: "deploy/start"},
		{
			name:  "after a create, before its WAL line",
			c:     crashCase{kind: KillRandomTime},
			steps: []string{"sent upload", "applied upload", "sent create", "applied create", "kill"},
			want:  jobWrite,
		},
		{
			name:  "after the create's WAL line",
			c:     crashCase{kind: KillRandomTime},
			steps: []string{"sent create", "applied create", "wal", "kill"},
			want:  "jobs.foo/wal",
		},
		{
			name:  "a WAL line of the node from before its last write doesn't count",
			c:     crashCase{kind: KillRandomTime},
			steps: []string{"wal", "sent create", "applied create", "kill"},
			want:  jobWrite,
		},
		{
			name:  "after Finalize removed the WAL",
			c:     crashCase{kind: KillRandomTime},
			// The state upload after Finalize: the WAL is gone by the time that write is applied.
			steps: []string{"wal", "sent create", "applied create", "wal-remove", "sent upload", "applied upload", "kill"},
			want:  "deploy/finalized",
		},
		{
			name:  "a write in flight at the kill",
			c:     crashCase{kind: KillRandomTime},
			steps: []string{"sent upload", "applied upload", "sent create", "kill", "applied create"},
			want:  "",
		},
		{
			name:  "a write that reaches the server after the kill",
			c:     crashCase{kind: KillRandomTime},
			steps: []string{"sent upload", "applied upload", "kill", "sent create", "applied create"},
			want:  "",
		},
		{
			name:  "after-write kills at the killed write",
			c:     crashCase{kind: KillAfterWrite, name: jobWrite},
			steps: []string{"sent upload", "applied upload", "sent create", "applied create"},
			want:  jobWrite,
		},
		{
			name:  "before-write: the write before the reset one",
			c:     crashCase{kind: KillBeforeWrite, name: jobWrite},
			steps: []string{"sent upload", "applied upload", "sent create"},
			want:  "deploy/write-file-files-a.py",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ic, walPath := newTestInterceptor(t, tt.c)
			requests := map[string]testserver.RecordedRequest{"upload": crashUpload, "create": crashJobCreate}
			for _, step := range tt.steps {
				switch step {
				case "kill":
					ic.kill()
				case "wal":
					f, err := os.OpenFile(walPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
					require.NoError(t, err)
					_, err = f.WriteString(jobWAL)
					require.NoError(t, err)
					require.NoError(t, f.Close())
				case "wal-remove":
					require.NoError(t, os.Remove(walPath))
				default:
					action, name, _ := strings.Cut(step, " ")
					if action == "sent" {
						ic.FaultKind(requests[name])
					} else {
						ic.Responded(requests[name])
					}
				}
			}
			assert.True(t, ic.killed, "the case killed the deploy")
			assert.Equal(t, tt.want, nearestEvent(tt.c, ic))
		})
	}
}

// newTestInterceptor returns an interceptor whose process has already exited, so a kill only notes
// what was applied, and the path of the WAL it reads.
func newTestInterceptor(t *testing.T, c crashCase) (*crashInterceptor, string) {
	run := &killableProcess{started: make(chan struct{}), done: make(chan struct{}), exited: true}
	close(run.started)
	close(run.done)
	walPath := filepath.Join(t.TempDir(), "resources.json.wal")
	ic := &crashInterceptor{
		c:         c,
		run:       run,
		normalize: pathNormalizer("abc"),
		nodeSteps: map[string]map[string]bool{},
		pending:   map[string][]string{},
		walPath:   walPath,
	}
	return ic, walPath
}
