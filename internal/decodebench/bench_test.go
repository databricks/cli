package decodebench

import (
	"bytes"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/combin"
	"github.com/databricks/cli/internal/decodebench/core"
	"github.com/databricks/cli/internal/decodebench/gen"
	"github.com/databricks/cli/internal/decodebench/inputs"
	"github.com/databricks/cli/internal/decodebench/unsafetab"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"go.yaml.in/yaml/v4"
)

var sink any

// warm runs lazy init (table building, struct-info caches) outside the timed
// region; BenchmarkInit and the cold-start measurement cover it.
func warm(dec Decoder) {
	var root config.Root
	dec.Decode("databricks.yml", parse(nil, inputs.Wide()), &root)
}

// BenchmarkDecode measures decode only: the YAML is parsed outside the loop.
func BenchmarkDecode(b *testing.B) {
	for _, in := range inputs.All() {
		doc := parse(b, in.Data)
		b.Run(in.Name, func(b *testing.B) {
			for _, dec := range Decoders {
				b.Run(dec.Name, func(b *testing.B) {
					warm(dec)
					cpuLoop(b, func() {
						var root config.Root
						sink = dec.Decode("databricks.yml", doc, &root)
					})
				})
			}
			// Side-channel cost: the generated decoder with entries discarded
			// (not a valid decode).
			b.Run("gen_no_sidechannel", func(b *testing.B) {
				cpuLoop(b, func() {
					var root config.Root
					sink = gen.DecodeState(core.NewStateDiscard("databricks.yml"), doc, &root)
				})
			})
			// References without a side channel.
			b.Run("ref_node_decode_any", func(b *testing.B) {
				cpuLoop(b, func() {
					var v any
					if err := doc.Decode(&v); err != nil {
						panic(err)
					}
					sink = v
				})
			})
			dv, _, err := yamlloader.LoadYAMLWithDiagnostics("databricks.yml", bytes.NewReader(in.Data))
			if err != nil {
				panic(err)
			}
			b.Run("ref_cli_totyped", func(b *testing.B) {
				cpuLoop(b, func() {
					var root config.Root
					if err := convert.ToTyped(&root, dv); err != nil {
						panic(err)
					}
					sink = root
				})
			})
		})
	}
}

// BenchmarkParseDecode includes YAML parsing.
func BenchmarkParseDecode(b *testing.B) {
	for _, in := range inputs.All() {
		b.Run(in.Name, func(b *testing.B) {
			b.Run("parse_only", func(b *testing.B) {
				cpuLoop(b, func() {
					var doc yaml.Node
					if err := yaml.Unmarshal(in.Data, &doc); err != nil {
						panic(err)
					}
					sink = &doc
				})
			})
			for _, dec := range Decoders {
				b.Run(dec.Name, func(b *testing.B) {
					warm(dec)
					cpuLoop(b, func() {
						var doc yaml.Node
						if err := yaml.Unmarshal(in.Data, &doc); err != nil {
							panic(err)
						}
						var root config.Root
						sink = dec.Decode("databricks.yml", &doc, &root)
					})
				})
			}
			b.Run("ref_cli_dyn_totyped", func(b *testing.B) {
				cpuLoop(b, func() {
					dv, _, err := yamlloader.LoadYAMLWithDiagnostics("databricks.yml", bytes.NewReader(in.Data))
					if err != nil {
						panic(err)
					}
					var root config.Root
					if err := convert.ToTyped(&root, dv); err != nil {
						panic(err)
					}
					sink = root
				})
			})
		})
	}
}

// BenchmarkInit measures building the init-time tables of the approaches that
// have them. The generated table and generated decoders have none (static
// data), except table.rtypes, which costs one reflect.TypeFor per type.
func BenchmarkInit(b *testing.B) {
	b.Run("unsafetab", func(b *testing.B) {
		cpuLoop(b, func() {
			sink = unsafetab.Build()
		})
	})
	b.Run("combin", func(b *testing.B) {
		cpuLoop(b, func() {
			sink = combin.Build()
		})
	})
}

// BenchmarkSideChannel compares side-channel representations, built from the
// flat entries every decoder produces: the flat slice itself (no extra cost),
// a map keyed by path string, and a tree mirroring the value. Lookup is
// measured for every entry path.
func BenchmarkSideChannel(b *testing.B) {
	for _, name := range []string{"refs"} {
		var data []byte
		for _, in := range inputs.All() {
			if in.Name == name {
				data = in.Data
			}
		}
		doc := parse(b, data)
		var root config.Root
		res := Decoders[0].Decode("databricks.yml", doc, &root)
		paths := make([]string, len(res.Entries))
		for i := range res.Entries {
			paths[i] = res.EntryPath(int32(i))
		}
		b.Run(name+"/build/pathmap", func(b *testing.B) {
			cpuLoop(b, func() {
				sink = core.BuildPathMap(res)
			})
		})
		b.Run(name+"/build/tree", func(b *testing.B) {
			cpuLoop(b, func() {
				sink = core.BuildTree(res)
			})
		})
		pm := core.BuildPathMap(res)
		tr := core.BuildTree(res)
		segs := make([][]core.Seg, len(paths))
		for i := range paths {
			segs[i] = res.EntrySegs(int32(i))
		}
		b.Run(name+"/lookup/pathmap", func(b *testing.B) {
			cpuLoop(b, func() {
				for _, p := range paths {
					if _, ok := pm[p]; !ok {
						panic(p)
					}
				}
			})
		})
		b.Run(name+"/lookup/tree", func(b *testing.B) {
			cpuLoop(b, func() {
				for _, p := range segs {
					if tr.Lookup(p) == nil {
						panic(p)
					}
				}
			})
		})
	}
}
