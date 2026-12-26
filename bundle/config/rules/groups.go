package rules

// The current user, the Git details, the sync mode and the workspace paths, in the order the
// steps of initialize had: an error of an earlier step leaves the later fields as the files wrote
// them.
//spec:group Workspace: current_user, git, sync_mode, workspace

// Autodeploy loads the Git details alone.
//spec:group Git: git
