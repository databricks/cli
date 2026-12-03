package databrickscfg

import (
	"net/url"

	"github.com/databricks/cli/libs/databrickscfg/profile"
)

// normalizeHost returns profile.CanonicalHost of host, so that every host
// comparison in this package agrees with the profile package. Unlike
// profile.CanonicalHost, it returns a host without a scheme unchanged
// instead of assuming https.
func normalizeHost(host string) string {
	u, err := url.Parse(host)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return host
	}
	return profile.CanonicalHost(host)
}
