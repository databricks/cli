package internal

import (
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
)

func TestToLiteboxCase(t *testing.T) {
	caseHome := liteboxCaseHome("token")
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "home itself",
			in:   "/Users/tester@databricks.com",
			want: caseHome,
		},
		{
			name: "path under the home in a JSON body",
			in:   `{"path":"/Workspace/Users/tester@databricks.com/.bundle/x","parent":"/Users/tester@databricks.com"}`,
			want: `{"path":"/Workspace` + caseHome + `/.bundle/x","parent":"` + caseHome + `"}`,
		},
		{
			name: "doubled slashes",
			in:   `{"path":"//Workspace/Users/tester@databricks.com/x","p":"//Users/tester@databricks.com"}`,
			want: `{"path":"//Workspace` + caseHome + `/x","p":"/` + caseHome + `"}`,
		},
		{
			name: "doubled slash inside another path",
			in:   "/Shared//Users/tester@databricks.com/x",
			want: "/Shared//Users/tester@databricks.com/x",
		},
		{
			name: "home nested in a path under the home",
			in:   `/Users/tester@databricks.com/Users/tester@databricks.com/x,"/Workspace/Users/tester@databricks.com/Workspace//Users/tester@databricks.com"`,
			want: caseHome + `/Users/tester@databricks.com/x,"/Workspace` + caseHome + `/Workspace//Users/tester@databricks.com"`,
		},
		{
			name: "longer user name",
			in:   "/Users/tester@databricks.com.other/x",
			want: "/Users/tester@databricks.com.other/x",
		},
		{
			name: "home inside another path",
			in:   `{"a":"/Shared/archive/Users/tester@databricks.com/x","b":"file:///Users/tester@databricks.com/repo"}`,
			want: `{"a":"/Shared/archive/Users/tester@databricks.com/x","b":"file:///Users/tester@databricks.com/repo"}`,
		},
		{
			name: "folder named like the home",
			in:   "/Users/tester@databricks.com (archive)/x",
			want: "/Users/tester@databricks.com (archive)/x",
		},
		{
			name: "no home",
			in:   "/Shared/x",
			want: "/Shared/x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, toLiteboxCase(tt.in, caseHome))
		})
	}
}

func TestLiteboxCaseHomeIsPerTest(t *testing.T) {
	user := liteboxCaseHome(testserver.UserNameTokenPrefix + "abc")
	assert.Equal(t, user, liteboxCaseHome(testserver.GuestServicePrincipalTokenPrefix+"abc"))
	assert.NotEqual(t, user, liteboxCaseHome(testserver.UserNameTokenPrefix+"def"))
}
