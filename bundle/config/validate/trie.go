package validate

import (
	"fmt"
	"sync"

	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/libs/dyn"
)

// The tries are built from static generated tables, so build each once per process.
// They are only read after construction ([dyn.TrieNode.SearchPath] does not modify the trie),
// so concurrent validations can share them.
var (
	enumTrie     = sync.OnceValues(func() (*dyn.TrieNode, error) { return newFieldTrie(generated.EnumFields, "enum") })
	requiredTrie = sync.OnceValues(func() (*dyn.TrieNode, error) { return newFieldTrie(generated.RequiredFields, "required") })
)

// newFieldTrie returns a prefix tree of the patterns keying fields.
func newFieldTrie(fields map[string][]string, kind string) (*dyn.TrieNode, error) {
	trie := &dyn.TrieNode{}
	for k := range fields {
		pattern, err := dyn.NewPatternFromString(k)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q for %s field validation: %w", k, kind, err)
		}

		err = trie.Insert(pattern)
		if err != nil {
			return nil, fmt.Errorf("failed to insert pattern %q into trie: %w", k, err)
		}
	}
	return trie, nil
}
