* After a deploy whose update reached the workspace but not the state (it was killed or got an error back), the next deploy records the applied values instead of leaving the state stale for good.
