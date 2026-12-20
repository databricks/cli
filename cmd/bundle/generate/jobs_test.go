package generate

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type jobRequestLog struct {
	mu       sync.Mutex
	requests []string
}

func (l *jobRequestLog) add(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
}

func (l *jobRequestLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.requests...)
}

// The server replaces the external workspace so the test can check every request.
func setupJobGenerateTest(t *testing.T, handler http.HandlerFunc) *jobRequestLog {
	t.Helper()
	testutil.CleanupEnvironment(t)
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.WriteFile("databricks.yml", []byte("bundle:\n  name: example\ninclude:\n  - work/*.yml\n"), 0o644))

	requests := &jobRequestLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			http.NotFound(w, r)
			return
		}
		requests.add(r)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_HOST", server.URL)
	t.Setenv("DATABRICKS_TOKEN", "test-token")
	return requests
}

func runGenerateJob(t *testing.T, args ...string) error {
	t.Helper()
	cmd := NewGenerateJobCommand()
	cmd.Flags().String("key", "", "resource key")
	cmd.SetContext(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, io.Discard, cmdio.TestOptions{})))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	return cmd.Execute()
}

func TestGenerateJobConfigOnly(t *testing.T) {
	tests := []struct {
		name       string
		firstPage  string
		secondPage string
		wantYAML   string
		wantCalls  []string
	}{
		{
			name: "workspace notebook and python",
			firstPage: `{"job_id":123,"settings":{"name":"Daily Orders","tasks":[` +
				`{"task_key":"notebook","notebook_task":{"notebook_path":"/Workspace/orders/report"}},` +
				`{"task_key":"python","spark_python_task":{"python_file":"/Workspace/orders/daily.py"}}]}}`,
			wantYAML: `resources:
  jobs:
    daily_orders:
      name: Daily Orders
      tasks:
        - task_key: notebook
          notebook_task:
            notebook_path: /Workspace/orders/report
        - task_key: python
          spark_python_task:
            python_file: /Workspace/orders/daily.py
`,
			wantCalls: []string{"GET /api/2.2/jobs/get?job_id=123"},
		},
		{
			name: "git job with workspace override",
			firstPage: `{"job_id":123,"settings":{"name":"Daily Orders",` +
				`"git_source":{"git_url":"https://git.example.test/org/repo","git_provider":"github","git_branch":"main"},` +
				`"tasks":[{"task_key":"git","notebook_task":{"notebook_path":"src/report","source":"GIT"}},` +
				`{"task_key":"workspace","spark_python_task":{"python_file":"/Workspace/orders/daily.py","source":"WORKSPACE"}}]}}`,
			wantYAML: `resources:
  jobs:
    daily_orders:
      name: Daily Orders
      tasks:
        - task_key: git
          notebook_task:
            notebook_path: src/report
            source: GIT
        - task_key: workspace
          spark_python_task:
            python_file: /Workspace/orders/daily.py
            source: WORKSPACE
      git_source:
        git_branch: main
        git_provider: github
        git_url: https://git.example.test/org/repo
`,
			wantCalls: []string{"GET /api/2.2/jobs/get?job_id=123"},
		},
		{
			name: "paginated tasks and clusters",
			firstPage: `{"job_id":123,"next_page_token":"page2","settings":{"name":"Daily Orders",` +
				`"job_clusters":[{"job_cluster_key":"first"}],` +
				`"tasks":[{"task_key":"first","notebook_task":{"notebook_path":"/Workspace/orders/first"}}]}}`,
			secondPage: `{"job_id":123,"settings":{"job_clusters":[{"job_cluster_key":"second"}],` +
				`"tasks":[{"task_key":"last","spark_python_task":{"python_file":"/Workspace/orders/last.py"}}]}}`,
			wantYAML: `resources:
  jobs:
    daily_orders:
      name: Daily Orders
      job_clusters:
        - job_cluster_key: first
        - job_cluster_key: second
      tasks:
        - task_key: first
          notebook_task:
            notebook_path: /Workspace/orders/first
        - task_key: last
          spark_python_task:
            python_file: /Workspace/orders/last.py
`,
			wantCalls: []string{
				"GET /api/2.2/jobs/get?job_id=123",
				"GET /api/2.2/jobs/get?job_id=123&page_token=page2",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requests := setupJobGenerateTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/2.2/jobs/get" || r.Method != http.MethodGet {
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Query().Get("page_token") == "page2" {
					fmt.Fprint(w, tc.secondPage)
				} else {
					fmt.Fprint(w, tc.firstPage)
				}
			})

			work, err := filepath.Abs("work")
			require.NoError(t, err)
			err = runGenerateJob(t, "--existing-job-id", "123", "--key", "daily_orders", "--config-only", "--config-dir", work)
			require.NoError(t, err)
			files, err := os.ReadDir(work)
			require.NoError(t, err)
			require.Len(t, files, 1)
			assert.Equal(t, "daily_orders.job.yml", files[0].Name())
			actual, err := os.ReadFile(filepath.Join(work, files[0].Name()))
			require.NoError(t, err)
			assert.Equal(t, tc.wantYAML, string(actual))
			_, err = os.Stat("src")
			assert.ErrorIs(t, err, os.ErrNotExist)
			assert.Equal(t, tc.wantCalls, requests.all())
		})
	}
}

func TestGenerateJobConfigOnlyRejectsIncompatibleFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "bind",
			args: []string{"--bind"},
			want: "--config-only cannot be used with --bind",
		},
		{
			name: "python download",
			args: []string{"--download-spark-python-files"},
			want: "--config-only cannot be used with --download-spark-python-files",
		},
		{
			name: "explicit default source directory",
			args: []string{"--source-dir", "src"},
			want: "--config-only cannot be used with --source-dir",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requests := setupJobGenerateTest(t, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "unexpected request", http.StatusBadRequest)
			})
			args := append([]string{"--existing-job-id", "123", "--config-only"}, tc.args...)
			assert.EqualError(t, runGenerateJob(t, args...), tc.want)
			assert.Empty(t, requests.all())
			_, err := os.Stat("resources")
			assert.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestGenerateJobConfigOnlyPreservesExistingFiles(t *testing.T) {
	requests := setupJobGenerateTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.2/jobs/get" || r.Method != http.MethodGet {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"job_id":123,"settings":{"name":"Daily Orders","tasks":[{"task_key":"notebook","notebook_task":{"notebook_path":"/Workspace/orders/archived/old"}}]}}`)
	})
	require.NoError(t, os.MkdirAll("resources", 0o755))
	require.NoError(t, os.MkdirAll("src", 0o755))
	require.NoError(t, os.WriteFile("resources/daily_orders.yml", []byte("legacy config\n"), 0o644))
	require.NoError(t, os.WriteFile("resources/daily_orders.job.yml", []byte("existing config\n"), 0o644))
	require.NoError(t, os.WriteFile("src/old.py", []byte("existing source\n"), 0o644))

	err := runGenerateJob(t, "--existing-job-id", "123", "--config-only")
	require.ErrorContains(t, err, "already exists. Use --force to overwrite")
	contents, err := os.ReadFile("resources/daily_orders.job.yml")
	require.NoError(t, err)
	assert.Equal(t, "existing config\n", string(contents))

	err = runGenerateJob(t, "--existing-job-id", "123", "--config-only", "--force")
	require.NoError(t, err)
	contents, err = os.ReadFile("resources/daily_orders.job.yml")
	require.NoError(t, err)
	assert.Equal(t, `resources:
  jobs:
    daily_orders:
      name: Daily Orders
      tasks:
        - task_key: notebook
          notebook_task:
            notebook_path: /Workspace/orders/archived/old
`, string(contents))
	legacy, err := os.ReadFile("resources/daily_orders.yml")
	require.NoError(t, err)
	assert.Equal(t, "legacy config\n", string(legacy))
	source, err := os.ReadFile("src/old.py")
	require.NoError(t, err)
	assert.Equal(t, "existing source\n", string(source))
	assert.Equal(t, []string{"GET /api/2.2/jobs/get?job_id=123", "GET /api/2.2/jobs/get?job_id=123"}, requests.all())
}

func TestGenerateJobStillDownloadsNotebooksByDefault(t *testing.T) {
	requests := setupJobGenerateTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.2/jobs/get":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"job_id":123,"settings":{"name":"Daily Orders","tasks":[{"task_key":"notebook","notebook_task":{"notebook_path":"/Workspace/orders/report"}},{"task_key":"python","spark_python_task":{"python_file":"/Workspace/orders/daily.py"}}]}}`)
		case "/api/2.0/workspace/get-status":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object_type":"NOTEBOOK","language":"PYTHON","repos_export_format":"SOURCE"}`)
		case "/api/2.0/workspace/export":
			fmt.Fprint(w, "print('notebook')\n")
		default:
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	})
	require.NoError(t, runGenerateJob(t, "--existing-job-id", "123"))
	config, err := os.ReadFile("resources/daily_orders.job.yml")
	require.NoError(t, err)
	assert.Equal(t, `resources:
  jobs:
    daily_orders:
      name: Daily Orders
      tasks:
        - task_key: notebook
          notebook_task:
            notebook_path: ../src/report.py
        - task_key: python
          spark_python_task:
            python_file: /Workspace/orders/daily.py
`, string(config))
	contents, err := os.ReadFile("src/report.py")
	require.NoError(t, err)
	assert.Equal(t, "print('notebook')\n", string(contents))
	assert.Equal(t, []string{
		"GET /api/2.2/jobs/get?job_id=123",
		"GET /api/2.0/workspace/get-status?path=%2FWorkspace%2Forders%2Freport&return_export_info=true",
		"GET /api/2.0/workspace/export?direct_download=true&format=SOURCE&path=%2FWorkspace%2Forders%2Freport",
	}, requests.all())
}
