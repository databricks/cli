package openssh

import "github.com/databricks/cli/libs/telemetry/protos"

// Telemetry maps the probe onto the telemetry message. It returns nil when nothing was
// observed, so a machine without ssh sends no local_ssh_client at all.
func (c Client) Telemetry() *protos.SshLocalClient {
	if c.Version == "" && c.Kex == nil {
		return nil
	}
	return &protos.SshLocalClient{
		OpensshVersion:           c.Version,
		KexMlkem768x25519Sha256:  c.kexSupport(KexMLKEM768X25519),
		KexSntrup761x25519Sha512: c.kexSupport(KexSNTRUP761X25519),
	}
}

// kexSupport is empty, and so omitted, when the algorithm list could not be read.
func (c Client) kexSupport(name string) protos.SshKexSupport {
	supported, known := c.SupportsKex(name)
	switch {
	case !known:
		return ""
	case supported:
		return protos.SshKexSupportSupported
	default:
		return protos.SshKexSupportUnsupported
	}
}
