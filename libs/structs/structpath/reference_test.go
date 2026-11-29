package structpath_test

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
)

func TestPureReferenceMatchesStructvar(t *testing.T) {
	for _, s := range []string{
		"${var.foo}",
		"${resources.jobs.foo.tasks[1].env.key}",
		"${var.résumé_2}",
		"${_private.x}",
		"${resources.jobs.00_job.id}",
		"${resources.jobs.123.id}",
		"${resources.jobs._1.id}",
		"${resources.jobs.0job_.id}",
		"${var.foo.1}",
		"${2fa.token}",
		"${1h}",
		"${1}",
		"${var.foo[0][1]}",
		"${var.jobs['my_job']}",
		"${var.-foo}",
		"${var.foo-}",
		"${var.foo}${var.bar}",
		"prefix_${var.field}",
		"$${var.escaped}",
		"${}",
		"plain_string",
		"",
	} {
		_, ok := structpath.PureReferenceToPath(s)
		assert.Equal(t, structvar.IsPureVariableReference(s), ok, s)
		assert.Equal(t, structvar.IsPureVariableReference(s), structpath.IsPureReference(s), s)
	}
}
