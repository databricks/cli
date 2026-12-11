package keys

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// maxSecretNameLength is the longest secret name the Secrets API accepts.
// https://docs.databricks.com/api/workspace/secrets/putsecret
const maxSecretNameLength = 128

const (
	clientPrivateKeyName = "client-private-key"
	clientPublicKeyName  = "client-public-key"
	serverPrivateKeyName = "server-private-key"
	serverPublicKeyName  = "server-public-key"
)

// SecretNames are the names of the secrets that hold the keys of one session in a keys scope.
type SecretNames struct {
	ClientPrivateKey string
	ClientPublicKey  string
	ServerPrivateKey string
	ServerPublicKey  string
}

// SessionSecretNames returns the names of the secrets that hold the keys of a session in the
// user's keys scope. sessionID is the cluster ID for dedicated clusters and the connection name
// for serverless. The client and the server each derive the names with this function. A server
// runs the binary of the client that started it, but a --metadata reconnect can come from a
// later CLI version, so the names of a session must stay the same from one version to the next.
func SessionSecretNames(sessionID string, serverless bool) SecretNames {
	key := sessionKey(sessionID, serverless)
	return SecretNames{
		ClientPrivateKey: clientPrivateKeyName + "-" + key,
		ClientPublicKey:  clientPublicKeyName + "-" + key,
		ServerPrivateKey: serverPrivateKeyName + "-" + key,
		ServerPublicKey:  serverPublicKeyName + "-" + key,
	}
}

// sessionKey returns the part of a secret name that identifies the session. The "conn-" and
// "cluster-" prefixes keep a serverless connection apart from a dedicated cluster, because
// --name accepts strings shaped like cluster IDs.
//
// The Secrets API accepts only letters, digits, ".", "_" and "-" in a secret name, and at most
// maxSecretNameLength characters. A key with other characters has them replaced, and one that
// is too long for the longest of the four names is cut. Either then ends in "." and a hash of
// the original key, so keys that differ only in what was replaced or cut stay different. A key
// that contains "." is hashed too, so that no key kept as it is can equal a hashed one.
// Connection names and cluster IDs never contain ".".
func sessionKey(sessionID string, serverless bool) string {
	key := "cluster-" + sessionID
	if serverless {
		key = "conn-" + sessionID
	}
	maxLength := maxSecretNameLength - len(clientPrivateKeyName+"-")
	safe := strings.Map(secretNameRune, key)
	if safe == key && len(key) <= maxLength && !strings.Contains(key, ".") {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	suffix := "." + hex.EncodeToString(sum[:4])
	return safe[:min(len(safe), maxLength-len(suffix))] + suffix
}

// secretNameRune returns r if a secret name may contain it, and "_" otherwise.
func secretNameRune(r rune) rune {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		return r
	}
	return '_'
}
