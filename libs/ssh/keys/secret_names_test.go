package keys_test

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/stretchr/testify/assert"
)

func TestSessionSecretNames(t *testing.T) {
	assert.Equal(t, keys.SecretNames{
		ClientPrivateKey: "client-private-key-conn-my-conn",
		ClientPublicKey:  "client-public-key-conn-my-conn",
		ServerPrivateKey: "server-private-key-conn-my-conn",
		ServerPublicKey:  "server-public-key-conn-my-conn",
	}, keys.SessionSecretNames("my-conn", true))

	assert.Equal(t, keys.SecretNames{
		ClientPrivateKey: "client-private-key-cluster-0123-456789-abcdefgh",
		ClientPublicKey:  "client-public-key-cluster-0123-456789-abcdefgh",
		ServerPrivateKey: "server-private-key-cluster-0123-456789-abcdefgh",
		ServerPublicKey:  "server-public-key-cluster-0123-456789-abcdefgh",
	}, keys.SessionSecretNames("0123-456789-abcdefgh", false))
}

// --name accepts a string shaped like a cluster ID, and a serverless connection with that name
// must not share keys with the cluster.
func TestSessionSecretNamesKeepConnectionsAndClustersApart(t *testing.T) {
	const id = "0123-456789-abcdefgh"
	assert.NotEqual(t, keys.SessionSecretNames(id, true), keys.SessionSecretNames(id, false))
	// Nor does a name that spells out the other kind's prefix.
	assert.NotEqual(t, keys.SessionSecretNames("cluster-"+id, true), keys.SessionSecretNames(id, false))
}

// The Secrets API accepts only letters, digits, ".", "_" and "-" in a secret name.
func TestSessionSecretNamesReplaceOtherCharacters(t *testing.T) {
	names := keys.SessionSecretNames("a b/c.d_é", true)
	assert.Equal(t, "client-public-key-conn-a_b_c.d__.7e4b54d129beda2f", names.ClientPublicKey)

	// Session IDs that differ only in replaced characters still get names of their own.
	assert.NotEqual(t, keys.SessionSecretNames("a b", true), keys.SessionSecretNames("a/b", true))
	assert.NotEqual(t, keys.SessionSecretNames("a b", true), keys.SessionSecretNames("a_b", true))
}

// The Secrets API accepts at most 128 characters in a secret name.
func TestSessionSecretNamesShortenLongSessionIDs(t *testing.T) {
	// "client-private-key-conn-" and this session ID make a name of exactly 128 characters.
	longest := strings.Repeat("a", 104)
	assert.Equal(t, "client-private-key-conn-"+longest, keys.SessionSecretNames(longest, true).ClientPrivateKey)

	tooLong := longest + "b"
	names := keys.SessionSecretNames(tooLong, true)
	assert.Equal(t, "client-private-key-conn-"+strings.Repeat("a", 87)+".0d819df7b0896c4a", names.ClientPrivateKey)
	assert.Equal(t, "server-public-key-conn-"+strings.Repeat("a", 87)+".0d819df7b0896c4a", names.ServerPublicKey)
	for _, name := range []string{names.ClientPrivateKey, names.ClientPublicKey, names.ServerPrivateKey, names.ServerPublicKey} {
		assert.LessOrEqual(t, len(name), 128)
	}

	// Session IDs that differ only past the cut still get names of their own.
	assert.NotEqual(t, names, keys.SessionSecretNames(longest+"c", true))
}

// A session ID kept as it is must not equal one that was cut or had characters replaced.
func TestSessionSecretNamesHashKeysWithDots(t *testing.T) {
	cut := keys.SessionSecretNames(strings.Repeat("a", 104)+"b", true)
	assert.NotEqual(t, cut, keys.SessionSecretNames(strings.Repeat("a", 87)+".0d819df7b0896c4a", true))
	assert.Equal(t, "client-public-key-conn-a.b.3970210779438117", keys.SessionSecretNames("a.b", true).ClientPublicKey)
}
