package aircmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseGPUType(t *testing.T) {
	tests := []struct {
		in   string
		want gpuType
	}{
		{"GPU_1xA10", gpuType1xA10},
		{"GPU_8xH100", gpuType8xH100},
		{"GPU_1xH100", gpuType1xH100},
		{"GPU_8xB300", gpuType8xB300},
		{"GPU_1xRTX6000", gpuType1xRTX6000},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseGPUType(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseGPUTypeInvalid(t *testing.T) {
	// Wrong casing is rejected rather than fixed up; legacy types (h100_80gb, a10)
	// can no longer be submitted; unknown types are rejected.
	for _, in := range []string{"gpu_1xa10", "GPU_1XA10", "gpu_8xb300", "gpu_1xrtx6000", "GPU_1XRTX6000", "RTX6000", "GPU_8xRTX6000", "GPU_2xH100", "h100_80gb", "a10", "b200", ""} {
		t.Run(in, func(t *testing.T) {
			_, err := parseGPUType(in)
			require.Error(t, err)
			assert.Equal(t, fmt.Sprintf("%q is not a recognized accelerator type", in), err.Error())
			// The CLI must not suggest types: only the workspace knows which it can use.
			assert.NotContains(t, err.Error(), "GPU_1xA10")
		})
	}
}

func TestGPUsPerNode(t *testing.T) {
	tests := []struct {
		in   gpuType
		want int
	}{
		{gpuType1xA10, 1},
		{gpuType1xH100, 1},
		{gpuType8xH100, 8},
		{gpuType8xB300, 8},
		{gpuType1xRTX6000, 1},
	}
	for _, tt := range tests {
		t.Run(string(tt.in), func(t *testing.T) {
			got, err := gpusPerNode(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	_, err := gpusPerNode(gpuType("nonsense"))
	require.Error(t, err)
}

func TestParsePriorityClass(t *testing.T) {
	for _, tc := range []struct {
		input   string
		want    priorityClass
		wantErr bool
	}{
		{
			input: "NORMAL",
			want:  priorityClassNormal,
		},
		{
			input: "  normal  ",
			want:  priorityClassNormal,
		},
		{
			input: "HIGH",
			want:  priorityClassHigh,
		},
		{
			input: " high ",
			want:  priorityClassHigh,
		},
		{
			input: "PREEMPTABLE",
			want:  priorityClassPreemptable,
		},
		{
			input: "preemptable",
			want:  priorityClassPreemptable,
		},
		{
			input: "critical",
			want:  priorityClassHigh,
		},
		{
			input: " best_effort ",
			want:  priorityClassPreemptable,
		},
		{
			input:   "urgent",
			wantErr: true,
		},
		{
			input:   "",
			wantErr: true,
		},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := parsePriorityClass(tc.input)
			if tc.wantErr {
				require.ErrorContains(t, err, "valid values are: NORMAL, HIGH, PREEMPTABLE")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestComputeConfigValidateNormalizesPriorityClass(t *testing.T) {
	for _, tc := range []struct {
		input   string
		want    string
		warning string
	}{
		{
			input: "high",
			want:  "HIGH",
		},
		{
			input: "preemptable",
			want:  "PREEMPTABLE",
		},
		{
			input:   "critical",
			want:    "HIGH",
			warning: "Warning: compute.priority_class CRITICAL is deprecated; use HIGH instead.",
		},
		{
			input:   "best_effort",
			want:    "PREEMPTABLE",
			warning: "Warning: compute.priority_class BEST_EFFORT is deprecated; use PREEMPTABLE instead.",
		},
	} {
		t.Run(tc.input, func(t *testing.T) {
			cfg := computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new("cap"), PriorityClass: new(tc.input)}
			require.NoError(t, cfg.validate())
			assert.Equal(t, tc.want, *cfg.PriorityClass)
			assert.Equal(t, tc.warning, cfg.priorityClassWarning())
		})
	}
}

func TestComputeConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     computeConfig
		wantErr string // substring; empty means the config is valid
	}{
		{"single node", computeConfig{NumAccelerators: 8, AcceleratorType: "GPU_8xH100"}, ""},
		{"multiple nodes", computeConfig{NumAccelerators: 16, AcceleratorType: "GPU_8xH100"}, ""},
		{"single-gpu partitions", computeConfig{NumAccelerators: 3, AcceleratorType: "GPU_1xH100"}, ""},
		{"pool id", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new(" capacity ")}, ""},
		{"empty pool id", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new(" ")}, "cannot be empty"},
		{"long pool id", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new(strings.Repeat("a", 256))}, "255 characters or less"},
		{"unknown type", computeConfig{NumAccelerators: 8, AcceleratorType: "b200"}, "accelerator_type"},
		{"legacy type rejected", computeConfig{NumAccelerators: 8, AcceleratorType: "h100_80gb"}, "accelerator_type"},
		{"non-positive count", computeConfig{NumAccelerators: 0, AcceleratorType: "GPU_1xH100"}, "must be positive"},
		{"count not a multiple", computeConfig{NumAccelerators: 4, AcceleratorType: "GPU_8xH100"}, "multiple of 8"},
		{"RTX6000 single node", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xRTX6000"}, ""},
		{"RTX6000 multiple nodes", computeConfig{NumAccelerators: 3, AcceleratorType: "GPU_1xRTX6000"}, ""},
		{"RTX6000 zero", computeConfig{NumAccelerators: 0, AcceleratorType: "GPU_1xRTX6000"}, "must be positive"},
		{"B300 single node", computeConfig{NumAccelerators: 8, AcceleratorType: "GPU_8xB300"}, ""},
		{"B300 two nodes", computeConfig{NumAccelerators: 16, AcceleratorType: "GPU_8xB300"}, ""},
		{"B300 three nodes", computeConfig{NumAccelerators: 24, AcceleratorType: "GPU_8xB300"}, ""},
		{"B300 count one", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_8xB300"}, "multiple of 8"},
		{"B300 count four", computeConfig{NumAccelerators: 4, AcceleratorType: "GPU_8xB300"}, "multiple of 8"},
		{"B300 count twelve", computeConfig{NumAccelerators: 12, AcceleratorType: "GPU_8xB300"}, "multiple of 8"},
		{"B300 zero", computeConfig{NumAccelerators: 0, AcceleratorType: "GPU_8xB300"}, "must be positive"},
		{"B300 negative", computeConfig{NumAccelerators: -8, AcceleratorType: "GPU_8xB300"}, "must be positive"},
		{"priority class", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new("cap"), PriorityClass: new("normal")}, ""},
		{"priority class requires reservation", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", PriorityClass: new("NORMAL")}, "requires compute.accelerator_pool_id"},
		{"invalid priority class", computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new("cap"), PriorityClass: new("urgent")}, "invalid priority_class"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestComputeConfigAcceleratorPool(t *testing.T) {
	for _, tc := range []struct {
		name    string
		poolID  *string
		want    *string
		wantErr string
	}{
		{name: "omitted"},
		{name: "explicit", poolID: new("pool-1"), want: new("pool-1")},
		{name: "trimmed", poolID: new(" pool-1 "), want: new("pool-1")},
		{name: "empty", poolID: new(""), wantErr: "compute.accelerator_pool_id cannot be empty"},
		{name: "blank", poolID: new("  "), wantErr: "compute.accelerator_pool_id cannot be empty"},
		{name: "maximum length", poolID: new(strings.Repeat("x", 255)), want: new(strings.Repeat("x", 255))},
		{name: "too long", poolID: new(strings.Repeat("x", 256)), wantErr: "compute.accelerator_pool_id must be 255 characters or less"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: tc.poolID}
			err := cfg.validate()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.AcceleratorPoolID)
		})
	}
}

func TestComputeConfigPriorityWithAcceleratorPool(t *testing.T) {
	cfg := computeConfig{NumAccelerators: 1, AcceleratorType: "GPU_1xH100", AcceleratorPoolID: new("pool-1"), PriorityClass: new("normal")}
	require.NoError(t, cfg.validate())
	assert.Equal(t, "NORMAL", *cfg.PriorityClass)
}
