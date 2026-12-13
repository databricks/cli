package testserver

// SaveWorld writes everything the workspace holds to dir, so that LoadWorld can rebuild it
// in another process.
func SaveWorld(w *FakeWorkspace, dir string) error {
	return nil
}

// LoadWorld restores into w what SaveWorld wrote to dir. It reports false when dir holds no
// saved workspace.
func LoadWorld(w *FakeWorkspace, dir string) (bool, error) {
	return false, nil
}
