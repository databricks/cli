# CLI version that predates the hashed_fields feature. Used by acceptance/bundle/hashing
cli=$(download_cli.py 1.16.1 "$FIXTURE_CACHE_DIR")
echo "CLI_1_16_1=$cli" >> "$FIXTURE_ENV"
