package rules

// The current user, the Git details, the sync mode and the workspace paths, in the order the
// steps of initialize had: an error of an earlier step leaves the later fields as the files wrote
// them.
//spec:group Workspace: current_user, git, sync_mode, workspace

// The check for "*" in resource keys runs right after the managed fields.
//spec:group ManagedFields: managed_fields, star_keys

// Autodeploy loads the Git details alone.
//spec:group Git: git

// The order initialize runs the groups in: a rule that reads a field another group writes sees
// its final value when that group runs before, and the value before it writes when it runs after.
//spec:sequence EntryChecks, Sync, Workspace, TargetMode, Fixups, Presets, ResourceKeys, PipelineDevelopment, Select, ManagedFields, Artifacts, Permissions
