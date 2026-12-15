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
	return SecretNames{
		ClientPrivateKey: SessionSecretName(clientPrivateKeyName, sessionID, serverless),
		ClientPublicKey:  SessionSecretName(clientPublicKeyName, sessionID, serverless),
		ServerPrivateKey: SessionSecretName(serverPrivateKeyName, sessionID, serverless),
		ServerPublicKey:  SessionSecretName(serverPublicKeyName, sessionID, serverless),
	}
}

// All returns the four names.
func (n SecretNames) All() []string {
	return []string{n.ClientPrivateKey, n.ClientPublicKey, n.ServerPrivateKey, n.ServerPublicKey}
}

// SessionSecretName returns the name of the session's secret base in the user's keys scope, for
// a caller that keeps more of a session's secrets there than its keys. base must be no longer than
// "client-private-key", the longest base sessionKey leaves room for.
func SessionSecretName(base, sessionID string, serverless bool) string {
	return base + "-" + sessionKey(sessionID, serverless)
}

// SessionOfSecretName returns the session whose secret is name, for the names SessionSecretNames
// gives and those SessionSecretName gives for one of bases. It finds only a session whose ID
// the names keep as it is: one that was cut or had characters replaced can't be read back.
func SessionOfSecretName(name string, serverless bool, bases ...string) (string, bool) {
	prefix := "cluster-"
	if serverless {
		prefix = "conn-"
	}
	for _, base := range append([]string{clientPrivateKeyName, clientPublicKeyName, serverPrivateKeyName, serverPublicKeyName}, bases...) {
		sessionID, ok := strings.CutPrefix(name, base+"-"+prefix)
		if ok && SessionSecretName(base, sessionID, serverless) == name {
			return sessionID, true
		}
	}
	return "", false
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
	suffix := "." + hex.EncodeToString(sum[:8])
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
