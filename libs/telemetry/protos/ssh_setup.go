package protos

// SshSetupEvent is emitted once per `databricks ssh setup` run, whatever its outcome. It is a
// separate event from SshTunnelEvent because setup is not a connection attempt, and the two have
// distinct event semantics.
type SshSetupEvent struct {
	// The local ssh client the configured host will be reached with. Omitted when nothing
	// could be learned about it.
	LocalSshClient *SshLocalClient `json:"local_ssh_client,omitempty"`
}
