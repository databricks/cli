package protos

// SshKexSupport says whether the local ssh client lists a key exchange algorithm. It is left
// unset, and so omitted, when `ssh -Q kex` could not be read, which keeps "unknown" apart from
// "not supported".
type SshKexSupport string

const (
	SshKexSupportUnspecified SshKexSupport = "TYPE_UNSPECIFIED"
	SshKexSupportSupported   SshKexSupport = "SUPPORTED"
	SshKexSupportUnsupported SshKexSupport = "UNSUPPORTED"
)

// SshLocalClient describes the local ssh client found on PATH: its OpenSSH version and whether
// it lists specific key exchange algorithms. Distributions and vendors build OpenSSH with
// different algorithm sets, so each algorithm is reported separately from the version.
//
// Every field is omitted when the probe that fills it failed, for example when ssh is not
// installed or is not OpenSSH.
type SshLocalClient struct {
	// OpenSSH version from `ssh -V`, e.g. "9.6p1". Only the version is sent, without the
	// vendor suffix or the TLS library version.
	OpensshVersion string `json:"openssh_version,omitempty"`

	// Whether `ssh -Q kex` lists mlkem768x25519-sha256 (OpenSSH 9.9 and later).
	KexMlkem768x25519Sha256 SshKexSupport `json:"kex_mlkem768x25519_sha256,omitempty"`

	// Whether `ssh -Q kex` lists sntrup761x25519-sha512@openssh.com (OpenSSH 8.5 and later).
	KexSntrup761x25519Sha512 SshKexSupport `json:"kex_sntrup761x25519_sha512,omitempty"`
}
