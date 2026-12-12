# The stand-ins for the claude, codex, gemini and copilot CLIs (see acceptance/cmd/aitools/script.prepare).
# One binary, copied under each name, since a PATH lookup finds a binary by name.
source ../lib.sh
cd "$TESTROOT"
go_build "$FIXTURE_OUT/fakeagent$EXE" ./internal/fakeagent
for name in claude codex gemini copilot; do
    # Rename over the old file: rewriting an executable in place keeps its inode, which macOS may kill on exec.
    cp "$FIXTURE_OUT/fakeagent$EXE" "$FIXTURE_OUT/$name$EXE.$$.tmp"
    mv -f "$FIXTURE_OUT/$name$EXE.$$.tmp" "$FIXTURE_OUT/$name$EXE"
done
echo "FAKE_AGENT_DIR=$FIXTURE_OUT" >> "$FIXTURE_ENV"
