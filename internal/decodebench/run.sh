#!/usr/bin/env bash
# Reproduces every number in the decodebench report.
#
#   internal/decodebench/run.sh [step...]     (from the repo root)
#
# Steps (default: all but fuzz): gen equiv bench size cold compile lines safety fuzz.
# Results go to $OUT (default /tmp/decodebench-results). COUNT (default 10)
# sets the benchmark repetitions; they run as COUNT separate passes over all
# benchmarks so that machine noise spreads evenly over the approaches.
set -euo pipefail

cd "$(dirname "$0")/../.."
OUT=${OUT:-/tmp/decodebench-results}
COUNT=${COUNT:-8}
BENCHTIME=${BENCHTIME:-0.3s}
FUZZTIME=${FUZZTIME:-10m}
PKG=./internal/decodebench
APPROACHES="refl gen unsafetab combin table_unsafe table_setters table_reflect"
mkdir -p "$OUT"

step_gen() {
	# The generated code must be up to date with the SDK structs.
	go run $PKG/cmd/codegen
	git diff --exit-code -- internal/decodebench/gen internal/decodebench/table
	go run $PKG/cmd/geninputs -dir "$OUT/inputs"
}

step_equiv() {
	go test $PKG -run 'TestEquivalence|TestDumpDetectsDifferences' -count=1 | tee "$OUT/equiv.txt"
}

step_bench() {
	go test -c -o "$OUT/decodebench.test" $PKG
	: >"$OUT/bench.txt"
	go version >>"$OUT/bench.txt"
	for i in $(seq "$COUNT"); do
		echo "pass $i/$COUNT" >&2
		"$OUT/decodebench.test" -test.run '^$' -test.bench . -test.benchmem -test.cpu 1 -test.benchtime "$BENCHTIME" -test.count 1 >>"$OUT/bench.txt"
	done
	# benchstat: go install golang.org/x/perf/cmd/benchstat@latest
	"$(go env GOPATH)/bin/benchstat" "$OUT/bench.txt" >"$OUT/benchstat.txt"
	cat "$OUT/benchstat.txt"
}

step_size() {
	: >"$OUT/size.txt"
	for kind in size cliwith; do
		for a in none $APPROACHES; do
			go build -trimpath -o "$OUT/bin/$kind-$a" "$PKG/cmd/$kind/$a"
			echo "$kind $a $(stat -c %s "$OUT/bin/$kind-$a")" | tee -a "$OUT/size.txt"
		done
	done
}

step_cold() {
	# Wall time of main (read + parse + first decode, including lazy init) in
	# a fresh process, and package init time from the runtime's inittrace.
	: >"$OUT/cold.txt"
	for f in tiny large; do
		for a in none $APPROACHES; do
			for i in $(seq 20); do
				echo "$f $a $("$OUT/bin/size-$a" "$OUT/inputs/$f.yml" | cut -d' ' -f1)"
			done
		done
	done >>"$OUT/cold.txt"
	for a in none $APPROACHES; do
		GODEBUG=inittrace=1 "$OUT/bin/size-$a" "$OUT/inputs/tiny.yml" 2>&1 >/dev/null |
			awk -v a="$a" '/^init/{t+=$5; b+=$8; n+=$10} END{printf "inittrace %s %.3f ms %d bytes %d allocs\n", a, t, b, n}'
	done | tee -a "$OUT/cold.txt"
	python3 - "$OUT/cold.txt" <<'EOF'
import sys, statistics, collections
d = collections.defaultdict(list)
for line in open(sys.argv[1]):
    p = line.split()
    if len(p) == 3 and p[0] in ("tiny", "large"):
        d[(p[0], p[1])].append(int(p[2]) / 1e6)
for (f, a), v in sorted(d.items()):
    print(f"cold {f:5} {a:14} median {statistics.median(v):8.2f} ms  min {min(v):8.2f} ms")
EOF
}

step_compile() {
	# Compile time of each decoder package alone: go tool compile with the
	# export data of its (prebuilt) dependencies, three runs each.
	: >"$OUT/compile.txt"
	for p in core refl gen unsafetab combin table; do
		go list -export -deps -f '{{if .Export}}packagefile {{.ImportPath}}={{.Export}}{{end}}' "$PKG/$p" >"$OUT/importcfg.$p"
		files=$(go list -f '{{range .GoFiles}}{{$.Dir}}/{{.}} {{end}}' "$PKG/$p")
		for i in 1 2 3; do
			/usr/bin/time -f "compile $p %e s wall %U s user %M KB maxrss" \
				go tool compile -p "github.com/databricks/cli/internal/decodebench/$p" -importcfg "$OUT/importcfg.$p" \
				-o "$OUT/$p.a" -c=4 $files
		done
	done 2>&1 | tee -a "$OUT/compile.txt"
}

step_lines() {
	(cd internal/decodebench && wc -l gen/*.go table/*.go refl/*.go unsafetab/*.go combin/*.go core/*.go schema/*.go cmd/codegen/*.go) | tee "$OUT/lines.txt"
}

step_safety() {
	go vet $PKG/... | tee "$OUT/vet.txt"
	go test -race -gcflags=all=-d=checkptr $PKG -run 'TestEquivalence' -count=1 2>&1 | tee "$OUT/race-checkptr.txt"
}

step_fuzz() {
	go test $PKG -run '^$' -fuzz FuzzDecoders -fuzztime "$FUZZTIME" 2>&1 | tail -20 | tee "$OUT/fuzz.txt"
}

steps=("$@")
if [ ${#steps[@]} -eq 0 ]; then
	steps=(gen equiv bench size cold compile lines safety)
fi
for s in "${steps[@]}"; do
	echo "== $s" >&2
	"step_$s"
done
