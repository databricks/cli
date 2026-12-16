package databrickscfg

import (
	"net/url"

	"github.com/databricks/cli/libs/databrickscfg/profile"
)

// normalizeHost returns profile.CanonicalHost of a host that has a scheme. It
// returns a host without a scheme unchanged instead of assuming https, so the
// loaders keep selecting the same profiles (and credentials) for such hosts.
func normalizeHost(host string) string {
	u, err := url.Parse(host)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return host
	}
	return profile.CanonicalHost(host)
}
