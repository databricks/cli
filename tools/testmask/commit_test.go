package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNamesTests(t *testing.T) {
	for _, msg := range []string{
		"run tests\n\naws: TestAccept/bundle/resources/jobs\n",
		"cloud: TestAccept/a",
		"gcp:TestAccept/a",
		"  azure: TestAccept/a   \n",
		"aws: TestAccept",
		"aws: TestFoo TestAccept/a",
		"aws: TestInvariant/no_drift",
		"cloud: TestInvariant",
	} {
		assert.True(t, NamesTests(msg), msg)
	}

	for _, msg := range []string{
		"",
		"Fix a bug",
		"dbr: TestAccept/a",
		"AWS: TestAccept/a",
		"see aws: TestAccept/a",
		"aws: TestAcceptance/a",
		"aws: TestInvariantVariants",
		"aws: TestFoo",
		"aws: fix flaky TestAccept retries",
		"aws:",
	} {
		assert.False(t, NamesTests(msg), msg)
	}
}

func TestRenamedInvariantNames(t *testing.T) {
	assert.Equal(t, []string{
		"TestAccept/bundle/invariant/no_drift is now TestInvariant/no_drift",
		"TestAccept/bundle/invariant is now TestInvariant",
	}, RenamedInvariantNames("run\n\naws: TestAccept/bundle/invariant/no_drift TestAccept/bundle/jobs\ncloud: TestAccept/bundle/invariant\n"))

	for _, msg := range []string{
		"aws: TestInvariant/no_drift",
		"aws: TestAccept/bundle/invariants",
		"aws: TestAccept/bundle",
		"see TestAccept/bundle/invariant/no_drift",
		"aws: fix TestAccept/bundle/invariant/no_drift",
	} {
		assert.Empty(t, RenamedInvariantNames(msg), msg)
	}
}
