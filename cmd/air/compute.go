package aircmd

import (
	"errors"
	"fmt"
	"strings"
)

// gpuType is a wire-facing accelerator type submitted to the training service.
// The number in the name is the partition count (e.g. GPU_8xH100 is 8 GPUs).
type gpuType string

const (
	gpuType1xA10     gpuType = "GPU_1xA10"
	gpuType8xH100    gpuType = "GPU_8xH100"
	gpuType1xH100    gpuType = "GPU_1xH100"
	gpuType8xB300    gpuType = "GPU_8xB300"
	gpuType1xRTX6000 gpuType = "GPU_1xRTX6000"
)

// parseGPUType resolves a YAML accelerator_type string to a gpuType. The match is
// exact: the server's lookup is case-sensitive. The error lists no types because
// which ones a workspace can use comes from the server, not this CLI.
func parseGPUType(value string) (gpuType, error) {
	switch gpuType(value) {
	case gpuType1xA10, gpuType8xH100, gpuType1xH100, gpuType8xB300, gpuType1xRTX6000:
		return gpuType(value), nil
	}
	return "", fmt.Errorf("%q is not a recognized accelerator type", value)
}

// priorityClass is the Jobs API scheduling priority within a GPU Pool.
type priorityClass string

const (
	priorityClassNormal      priorityClass = "NORMAL"
	priorityClassHigh        priorityClass = "HIGH"
	priorityClassPreemptable priorityClass = "PREEMPTABLE"
)

// parsePriorityClass trims and normalizes case.
func parsePriorityClass(value string) (priorityClass, error) {
	switch p := priorityClass(strings.ToUpper(strings.TrimSpace(value))); p {
	case priorityClassNormal, priorityClassHigh, priorityClassPreemptable:
		return p, nil
	}
	return "", fmt.Errorf("invalid priority_class %q: valid values are: NORMAL, HIGH, PREEMPTABLE", value)
}

// gpusPerNode returns the per-node GPU count, which is the partition count from
// the name (GPU_1xH100 -> 1, GPU_8xH100 -> 8). num_accelerators must be a
// round multiple of this since accelerators are allocated in whole nodes.
func gpusPerNode(g gpuType) (int, error) {
	switch g {
	case gpuType1xA10, gpuType1xH100, gpuType1xRTX6000:
		return 1, nil
	case gpuType8xH100, gpuType8xB300:
		return 8, nil
	}
	// Unreachable: callers resolve g through parseGPUType first, which rejects
	// unknown types. Kept as a defensive guard.
	return 0, fmt.Errorf("invalid GPU type %q", string(g))
}

// computeConfig is the `compute` block of the run YAML: which accelerators to
// use and how many.
type computeConfig struct {
	NumAccelerators   int     `yaml:"num_accelerators" help:"Total number of GPUs to allocate. Must be a positive multiple of the per-node GPU count. Single-node types require exactly that count." required:"yes" docs:"/machine-learning/ai-runtime/connecting/cli/yaml-config#accelerator-types"`
	AcceleratorType   string  `yaml:"accelerator_type" help:"Which accelerator to run on, e.g. GPU_1xA10. Matched case-sensitively." required:"yes" docs:"/machine-learning/ai-runtime/connecting/cli/yaml-config#accelerator-types"`
	AcceleratorPoolID *string `yaml:"accelerator_pool_id" help:"GPU Pool to run on, by ID. Must be 1-255 characters. List available pools with 'databricks air pools list'." group:"GPU Pools (optional)"`
	PriorityClass     *string `yaml:"priority_class" help:"Scheduling priority within the GPU Pool: NORMAL, HIGH, or PREEMPTABLE. Requires accelerator_pool_id." group:"GPU Pools (optional)"`
}

// validate checks the compute block against the backend's constraints.
func (c *computeConfig) validate() error {
	var first error
	c.checkFields(nil, func(err error) bool {
		first = err
		return false
	})
	return first
}

// checkFields returns the usable node count (zero if unavailable) and whether
// the caller wants to continue validation.
func (c *computeConfig) checkFields(unavailable map[string]bool, report func(error) bool) (int, bool) {
	const (
		typeField     = "compute.accelerator_type"
		countField    = "compute.num_accelerators"
		poolField     = "compute.accelerator_pool_id"
		priorityField = "compute.priority_class"
	)

	var gpu gpuType
	if !unavailable[typeField] {
		var err error
		gpu, err = parseGPUType(c.AcceleratorType)
		if err != nil && !report(fmt.Errorf("compute.accelerator_type: %w. Run 'databricks air run -h config.compute' to see the types available in your workspace", err)) {
			return 0, false
		}
	}

	nodeCount := 0
	if !unavailable[countField] {
		var err error
		if c.NumAccelerators <= 0 {
			err = fmt.Errorf("compute.num_accelerators must be positive, got %d", c.NumAccelerators)
		} else if gpu != "" {
			perNode, gpuErr := gpusPerNode(gpu)
			if gpuErr != nil {
				err = gpuErr
			} else if c.NumAccelerators%perNode != 0 {
				err = fmt.Errorf("compute.num_accelerators for %s must be a multiple of %d, got %d", c.AcceleratorType, perNode, c.NumAccelerators)
			} else {
				nodeCount = c.NumAccelerators / perNode
			}
		}
		if err != nil && !report(err) {
			return 0, false
		}
	}

	if !unavailable[poolField] && c.AcceleratorPoolID != nil {
		v := strings.TrimSpace(*c.AcceleratorPoolID)
		switch {
		case v == "":
			if !report(errors.New("compute.accelerator_pool_id cannot be empty")) {
				return nodeCount, false
			}
		case len(v) > 255:
			if !report(fmt.Errorf("compute.accelerator_pool_id must be 255 characters or less, got %d", len(v))) {
				return nodeCount, false
			}
		default:
			*c.AcceleratorPoolID = v
		}
	}

	if !unavailable[priorityField] && c.PriorityClass != nil {
		p, err := parsePriorityClass(*c.PriorityClass)
		switch {
		case err != nil:
			return nodeCount, report(fmt.Errorf("compute.priority_class: %w", err))
		case !unavailable[poolField] && c.AcceleratorPoolID == nil:
			// A priority class only ranks pending work within a pool, so it requires
			// one.
			return nodeCount, report(errors.New("compute.priority_class requires compute.accelerator_pool_id — priority applies only within a GPU Pool"))
		default:
			*c.PriorityClass = string(p)
		}
	}

	return nodeCount, true
}
