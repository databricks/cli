// Package inputs generates the benchmark bundles deterministically.
package inputs

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/schema"
	"go.yaml.in/yaml/v4"
)

type Input struct {
	Name string
	Data []byte
}

// All returns the four benchmark inputs.
func All() []Input {
	return []Input{
		{"tiny", Tiny()},
		{"large", Large(2000)},
		{"wide", Wide()},
		{"refs", Refs(2000)},
	}
}

func Tiny() []byte {
	return []byte(`bundle:
  name: tiny
resources:
  jobs:
    hello:
      name: hello
      tasks:
        - task_key: main
          notebook_task:
            notebook_path: ./hello.py
`)
}

// Large has n jobs, each with a job cluster, four tasks with libraries,
// permissions, tags, a schedule and notifications.
func Large(n int) []byte {
	var b strings.Builder
	b.WriteString("bundle:\n  name: large\nvariables:\n  catalog:\n    default: main\nresources:\n  jobs:\n")
	for i := range n {
		fmt.Fprintf(&b, `    job_%d:
      name: "Job %d ${var.catalog}"
      description: Generated job number %d
      max_concurrent_runs: %d
      timeout_seconds: 3600
      tags:
        team: data-eng
        cost_center: "cc-%d"
        env: prod
      schedule:
        quartz_cron_expression: "0 0 %d * * ?"
        timezone_id: UTC
        pause_status: UNPAUSED
      email_notifications:
        on_failure:
          - oncall-%d@example.com
        no_alert_for_skipped_runs: true
      permissions:
        - level: CAN_VIEW
          group_name: users
        - level: CAN_MANAGE_RUN
          user_name: owner-%d@example.com
        - level: CAN_MANAGE
          service_principal_name: sp-%d
      job_clusters:
        - job_cluster_key: main
          new_cluster:
            spark_version: 15.4.x-scala2.12
            node_type_id: i3.xlarge
            num_workers: %d
            autotermination_minutes: 30
            spark_conf:
              spark.speculation: "true"
              spark.sql.shuffle.partitions: "200"
            custom_tags:
              owner: team-%d
            aws_attributes:
              availability: SPOT_WITH_FALLBACK
              first_on_demand: 1
      tasks:
`, i, i, i, 1+i%4, i, i%24, i, i, i, 2+i%8, i%10)
		for t := range 4 {
			fmt.Fprintf(&b, "        - task_key: task_%d\n", t)
			if t > 0 {
				fmt.Fprintf(&b, "          depends_on:\n            - task_key: task_%d\n", t-1)
			}
			fmt.Fprintf(&b, `          job_cluster_key: main
          max_retries: %d
          retry_on_timeout: true
          timeout_seconds: %d
          notebook_task:
            notebook_path: ./notebooks/job_%d/task_%d.py
            base_parameters:
              date: "{{job.start_time.iso_date}}"
              run: "%d"
          libraries:
            - pypi:
                package: "requests==2.32.%d"
            - whl: ./dist/lib_%d-0.1-py3-none-any.whl
`, 1+t%3, 600*(t+1), i, t, t, t, i%5)
		}
	}
	return []byte(b.String())
}

// Refs has n ${var.x} references in fields that cannot hold a string, and
// written zeros, empty blocks and nulls.
func Refs(n int) []byte {
	var b strings.Builder
	b.WriteString("bundle:\n  name: refs\nvariables:\n  n:\n    default: 1\nresources:\n  jobs:\n")
	jobs := n / 5
	for i := range jobs {
		fmt.Fprintf(&b, `    job_%d:
      name: job_%d
      description: ""
      max_concurrent_runs: ${var.n_%d}
      timeout_seconds: ${var.timeout}
      email_notifications: ${var.notifications}
      health: null
      queue: {}
      tags: {}
      trigger:
        pause_status: ""
        periodic:
          interval: 0
          unit: HOURS
      tasks:
        - task_key: a
          max_retries: ${var.retries}
          retry_on_timeout: false
          min_retry_interval_millis: 0
          disable_auto_optimization: false
          libraries: ${var.libraries}
          notebook_task:
            notebook_path: ./a.py
            base_parameters: {}
        - task_key: b
          max_retries: 0
          timeout_seconds: 0
          run_if: ""
          depends_on: []
          spark_python_task:
            python_file: ./b.py
            parameters: []
`, i, i, i)
	}
	return []byte(b.String())
}

// Wide sets every field reachable from every resource type (one resource of
// each type), up to a nesting depth, with values synthesized from the schema.
func Wide() []byte {
	g := schema.Build(reflect.TypeFor[config.Root]())
	res := g.Lookup(reflect.TypeFor[config.Resources]())
	resources := map[string]any{}
	for _, f := range res.Fields {
		resources[f.Name] = map[string]any{"r1": synth(f.Type.Elem, f.Name, 0)}
	}
	doc := map[string]any{
		"bundle":    map[string]any{"name": "wide"},
		"resources": resources,
	}
	for _, name := range []string{"bundle", "workspace", "variables", "artifacts", "sync", "presets", "experimental", "permissions", "run_as", "scripts"} {
		for _, f := range g.Root.Fields {
			if f.Name == name {
				doc[name] = synth(f.Type, name, 0)
			}
		}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return out
}

const wideMaxDepth = 7

func synth(t *schema.Type, name string, depth int) any {
	switch t.Kind {
	case schema.String:
		return "s_" + name
	case schema.Bool:
		return true
	case schema.Int, schema.Int64:
		return 7
	case schema.Float64:
		return 1.5
	case schema.Any:
		return map[string]any{"a": []any{1, "x"}}
	case schema.Native:
		switch t.RT.Name() {
		case "Duration":
			return "300s"
		case "Time":
			return "2024-01-02T03:04:05Z"
		}
		return "a,b.c"
	case schema.Ptr:
		return synth(t.Elem, name, depth)
	case schema.Slice:
		if depth >= wideMaxDepth {
			return nil
		}
		return []any{synth(t.Elem, name, depth+1)}
	case schema.Map:
		if depth >= wideMaxDepth {
			return nil
		}
		return map[string]any{"k1": synth(t.Elem, name, depth+1)}
	case schema.Struct:
		if depth >= wideMaxDepth {
			return nil
		}
		m := map[string]any{}
		for _, f := range t.Fields {
			if v := synth(f.Type, f.Name, depth+1); v != nil {
				m[f.Name] = v
			}
		}
		return m
	}
	panic(t.Kind)
}

// Malformed lists small documents that exercise every diagnostic.
func Malformed() []Input {
	cases := map[string]string{
		"empty":           "",
		"null_root":       "null\n",
		"scalar_root":     "hello\n",
		"seq_root":        "- a\n- b\n",
		"wrong_kinds":     "bundle: [1, 2]\nresources:\n  jobs:\n    a:\n      name: {x: 1}\n      tasks: abc\n      tags: [a]\n      max_concurrent_runs: [1]\n      email_notifications: 5\n",
		"numbers":         "resources:\n  jobs:\n    a:\n      max_concurrent_runs: 1.5\n      timeout_seconds: 99999999999999999999\n      tasks:\n        - task_key: t\n          max_retries: 2.0\n          min_retry_interval_millis: 0x10\n  model_serving_endpoints:\n    m:\n      config:\n        traffic_config:\n          routes:\n            - traffic_percentage: 1e3\n",
		"floats":          "resources:\n  quality_monitors:\n    q:\n      inference_log:\n        granularities: [a]\n  model_serving_endpoints:\n    m:\n      ai_gateway:\n        rate_limits:\n          - calls: 9007199254740993\n",
		"unknown":         "bundel:\n  name: x\nresources:\n  jobs:\n    a:\n      nme: x\n      tasks:\n        - task_ky: t\n",
		"duplicates":      "bundle:\n  name: a\n  name: b\nresources:\n  jobs:\n    a: {name: x}\n    a: {name: y}\n",
		"bad_keys":        "? [a]\n: b\nresources:\n  jobs:\n    ? {x: 1}\n    : {}\n",
		"aliases":         "x-common: &c\n  spark_version: 15.4\n  num_workers: 2\nresources:\n  jobs:\n    a:\n      job_clusters:\n        - job_cluster_key: k\n          new_cluster: *c\n    b:\n      job_clusters:\n        - job_cluster_key: k\n          new_cluster: *c\n",
		"merge_key":       "resources:\n  jobs:\n    a: &a\n      name: x\n    b:\n      <<: *a\n      description: y\n",
		"nulls":           "bundle:\nworkspace: ~\ntargets:\n  dev: null\n  prod:\n    default: false\nresources:\n  jobs:\n    a:\n    b: {}\n",
		"any_values":      "variables:\n  v:\n    default: {a: [1, {b: c}], n: null, f: 1.5, t: true}\n  w:\n    default: [1, 2]\n  x:\n    default: ~\n",
		"bools":           "resources:\n  jobs:\n    a:\n      tasks:\n        - task_key: t\n          retry_on_timeout: yes\n          disable_auto_optimization: True\n          run_if: false\n",
		"refs_everywhere": "resources: ${var.r}\nbundle: ${var.b}\ninclude: ${var.i}\ntargets:\n  dev: ${var.t}\n",
		"tags":            "bundle:\n  name: !!binary aGVsbG8=\n  uuid: !custom x\nresources:\n  jobs:\n    a:\n      max_concurrent_runs: !!str 5\n",
		"natives":         "resources:\n  apps:\n    a:\n      health_check:\n        timeout: 30s\n    b:\n      health_check:\n        timeout: banana\n    c:\n      health_check:\n        timeout: ${var.t}\n    d:\n      health_check:\n        timeout: {x: 1}\n    e:\n      health_check:\n        timeout: \"\"\n",
		"script_hooks":    "scripts:\n  pre_deploy:\n    content: echo hi\n    env: {A: b}\nexperimental:\n  scripts:\n    preinit: echo\n",
	}
	names := make([]string, 0, len(cases))
	for k := range cases {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]Input, len(names))
	for i, k := range names {
		out[i] = Input{Name: k, Data: []byte(cases[k])}
	}
	return out
}
