// Command cookbook writes a small AI Runtime Cookbook tarball, laid out like
// GitHub's archive of a branch, to the path given as its argument.
package main

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"os"
	"path"
	"slices"
)

const topDir = "ai-runtime-cookbook-main"

// The getting-started/ray recipes package a bootstrap script from their parent
// directory, as the cookbook's do.
var files = map[string]string{
	"README.md": "# AI Runtime Cookbook\n",
	"language-models/sft-small/workload.yaml": "code_source:\n  root_path: .\ncommand: bash run.sh\n",
	"language-models/sft-small/train.py":      "print('training')\n",
	"language-models/sft-small/run.sh":        "#!/bin/sh\npython train.py\n",
	"getting-started/ray/README.md":           "# Ray\n",
	"getting-started/ray/ray_bootstrap.sh":    "#!/bin/sh\npython \"$RAY_ENTRYPOINT\"\n",
	"getting-started/ray/data/workload.yaml":  rayWorkload("data"),
	"getting-started/ray/data/data.py":        "print('data')\n",
	"getting-started/ray/train/workload.yaml": rayWorkload("train"),
	"getting-started/ray/train/train.py":      "print('train')\n",
}

var executable = map[string]bool{
	"language-models/sft-small/run.sh":     true,
	"getting-started/ray/ray_bootstrap.sh": true,
}

func rayWorkload(dir string) string {
	return "code_source:\n  root_path: ..\n  include_paths:\n    - ray_bootstrap.sh\n    - " + dir + "\n" +
		"command: RAY_ENTRYPOINT=" + dir + "/" + dir + ".py bash ray_bootstrap.sh\n"
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: cookbook <output.tar.gz>")
		os.Exit(2)
	}
	if err := write(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func write(out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	// GitHub's archives start with a global header that records the commit.
	if err := tw.WriteHeader(&tar.Header{
		Typeflag:   tar.TypeXGlobalHeader,
		Name:       "pax_global_header",
		PAXRecords: map[string]string{"comment": "0123456789abcdef0123456789abcdef01234567"},
		Format:     tar.FormatPAX,
	}); err != nil {
		return err
	}

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)

	written := map[string]bool{}
	writeDir := func(dir string) error {
		if written[dir] {
			return nil
		}
		written[dir] = true
		return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir + "/", Mode: 0o755})
	}
	if err := writeDir(topDir); err != nil {
		return err
	}
	for _, name := range names {
		var parents []string
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			parents = append(parents, dir)
		}
		slices.Reverse(parents)
		for _, dir := range parents {
			if err := writeDir(topDir + "/" + dir); err != nil {
				return err
			}
		}
		mode := int64(0o644)
		if executable[name] {
			mode = 0o755
		}
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: topDir + "/" + name, Mode: mode, Size: int64(len(body))}); err != nil {
			return err
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return f.Close()
}
