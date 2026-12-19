package cache

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
)

// CacheKey identifies an entry within a component. Construct it with Key.
// The zero value is invalid and bypasses the cache.
type CacheKey struct {
	parts [][]byte
}

// Key builds a key from length-prefixed string parts, so Key("ab", "c") and
// Key("a", "bc") differ. Key() and Key("") are invalid so an accidentally empty
// fingerprint cannot collide with another; multi-part keys such as Key("a", "")
// are valid.
func Key(parts ...string) CacheKey {
	if len(parts) == 0 || (len(parts) == 1 && parts[0] == "") {
		return CacheKey{}
	}
	raw := make([][]byte, len(parts))
	for i, p := range parts {
		raw[i] = []byte(p)
	}
	return CacheKey{parts: raw}
}

// deriveKey hashes the length-prefixed format, component, type fingerprint,
// schema version, release scope (for unversioned opaque types), raw part count,
// and each length-prefixed key part. Callers validate that key and typeFP are
// non-empty.
func deriveKey(format, component, typeFP, schemaVersion, releaseID string, opaqueType bool, key CacheKey) string {
	releaseScope := ""
	if opaqueType && schemaVersion == "" {
		releaseScope = "release:" + releaseID
	}
	h := sha256.New()
	for _, seg := range [5]string{format, component, typeFP, schemaVersion, releaseScope} {
		writeLP(h, []byte(seg))
	}
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(key.parts)))
	h.Write(n[:])
	for _, p := range key.parts {
		writeLP(h, p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeLP(h hash.Hash, b []byte) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(b)))
	h.Write(n[:])
	h.Write(b)
}
