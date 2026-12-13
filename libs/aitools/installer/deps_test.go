package installer

// depsWith returns DefaultDeps changed by change.
func depsWith(change func(*Deps)) *Deps {
	d := DefaultDeps()
	change(&d)
	return &d
}
