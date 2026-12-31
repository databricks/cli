package resources

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUndefinedServicePrincipalReference(t *testing.T) {
	servicePrincipals := map[string]*ServicePrincipal{"sp1": {}}
	tests := []struct {
		name          string
		serviceName   string
		wantKey       string
		wantUndefined bool
	}{
		{
			name:        "not a reference",
			serviceName: "app-id",
		},
		{
			name:          "undefined resource",
			serviceName:   "${resources.service_principals.missing.application_id}",
			wantKey:       "missing",
			wantUndefined: true,
		},
		{
			name:        "defined resource",
			serviceName: "${resources.service_principals.sp1.application_id}",
			wantKey:     "sp1",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			key, undefined := UndefinedServicePrincipalReference(servicePrincipals, test.serviceName)
			assert.Equal(t, test.wantKey, key)
			assert.Equal(t, test.wantUndefined, undefined)
		})
	}
}
