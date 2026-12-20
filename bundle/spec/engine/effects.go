package engine

import "github.com/databricks/cli/bundle/spec/rt"

// GitInfo is the effect git: the repository the bundle root is in, as git reports it. Its fields
// are "" when unknown. Branch is the branch checked out now; a user value for bundle.git.branch wins
// over it in the config, but not in the actual branch.
type GitInfo struct {
	// Worktree is the root of the worktree.
	Worktree  string
	Branch    string
	Commit    string
	OriginURL string
}

// hostValue is the effect host (spec `host`): the resolved workspace host, absent when unknown.
func (s *state) hostValue() rt.Opt[string] {
	return nonEmpty(s.in.Host)
}

// userField is a field of the effect user (spec `user`). Its fields are read here, and every
// derived value is a rule of the spec.
func (s *state) userField(name string) rt.Opt[string] {
	if s.in.User == nil {
		return rt.Opt[string]{}
	}
	switch name {
	case "user_name":
		return nonEmpty(s.in.User.UserName)
	case "display_name":
		return nonEmpty(s.in.User.DisplayName)
	}
	return rt.Opt[string]{}
}

// gitField is a field of the effect git (spec `git`).
func (s *state) gitField(name string) rt.Opt[string] {
	if s.in.Git == nil {
		return rt.Opt[string]{}
	}
	switch name {
	case "worktree":
		return nonEmpty(s.slash(s.in.Git.Worktree))
	case "branch":
		return nonEmpty(s.in.Git.Branch)
	case "commit":
		return nonEmpty(s.in.Git.Commit)
	case "origin_url":
		return nonEmpty(s.in.Git.OriginURL)
	}
	return rt.Opt[string]{}
}

// nonEmpty is a value that is written: "" is absent, as the JSON of the old config omits it.
func nonEmpty(v string) rt.Opt[string] {
	if v == "" {
		return rt.Opt[string]{}
	}
	return rt.Some(v)
}
