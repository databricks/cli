# The stand-ins for the claude, codex, gemini and copilot CLIs (see acceptance/cmd/aitools/script.prepare).
# One binary, copied under each name, since a PATH lookup finds a binary by name.
source ../lib.sh
cd "$TESTROOT"
go_build "$FIXTURE_CACHE_DIR/fakeagent$EXE" ./internal/fakeagent
for name in claude codex gemini copilot; do
    if cmp -s "$FIXTURE_CACHE_DIR/fakeagent$EXE" "$FIXTURE_CACHE_DIR/$name$EXE"; then
        continue
    fi
    # Rename over the old file: rewriting an executable in place keeps its inode, which macOS may kill on exec.
    cp "$FIXTURE_CACHE_DIR/fakeagent$EXE" "$FIXTURE_CACHE_DIR/$name$EXE.$$.tmp"
    mv -f "$FIXTURE_CACHE_DIR/$name$EXE.$$.tmp" "$FIXTURE_CACHE_DIR/$name$EXE"
done
echo "FAKE_AGENT_DIR=$FIXTURE_CACHE_DIR" >> "$FIXTURE_ENV"
