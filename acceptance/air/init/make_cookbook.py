#!/usr/bin/env python3
"""Write a small AI Runtime Cookbook tarball, laid out like GitHub's archive of a branch."""

import io
import sys
import tarfile

FILES = {
    "README.md": "# AI Runtime Cookbook\n",
    "language-models/sft-small/workload.yaml": "command: bash run.sh\n",
    "language-models/sft-small/train.py": "print('training')\n",
    "language-models/sft-small/run.sh": "#!/bin/sh\npython train.py\n",
    "getting-started/ray/README.md": "# Ray\n",
    "getting-started/ray/data/workload.yaml": "command: python data.py\n",
    "getting-started/ray/data/data.py": "print('data')\n",
}
EXECUTABLE = {"language-models/sft-small/run.sh"}
TOP = "ai-runtime-cookbook-main"


def add_dir(tar, name):
    info = tarfile.TarInfo(name + "/")
    info.type = tarfile.DIRTYPE
    info.mode = 0o755
    tar.addfile(info)


def main(out):
    # GitHub's archives start with a global header that records the commit.
    commit = {"comment": "0123456789abcdef0123456789abcdef01234567"}
    with tarfile.open(out, "w:gz", format=tarfile.PAX_FORMAT, pax_headers=commit) as tar:
        add_dir(tar, TOP)
        dirs = set()
        for name in sorted(FILES):
            parts = name.split("/")[:-1]
            for i in range(1, len(parts) + 1):
                d = "/".join(parts[:i])
                if d not in dirs:
                    dirs.add(d)
                    add_dir(tar, TOP + "/" + d)
            data = FILES[name].encode()
            info = tarfile.TarInfo(TOP + "/" + name)
            info.size = len(data)
            info.mode = 0o755 if name in EXECUTABLE else 0o644
            tar.addfile(info, io.BytesIO(data))


if __name__ == "__main__":
    main(sys.argv[1])
