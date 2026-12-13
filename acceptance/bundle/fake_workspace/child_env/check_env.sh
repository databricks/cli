# Reports whether this process can see a credential of the caller, without printing any value.
# REAL_TOKEN and SENTINEL_TOKEN hold the values to look for, so they are left out of the search.
seen=no
if env | grep -v -e '^REAL_TOKEN=' -e '^SENTINEL_TOKEN=' | grep -qF -e "$REAL_TOKEN" -e "$SENTINEL_TOKEN"; then
    seen=yes
fi
echo "$1: caller's credential visible=$seen" >&2
