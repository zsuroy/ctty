package ui

// fileBatchDeleteResultMsg reports the tally of a bulk delete. Shared by all
// remote file browsers so the confirmation/status handling stays identical.
type fileBatchDeleteResultMsg struct {
	total   int
	removed int
	failed  int
}

// fileSelection holds multi-selection state shared by the remote file
// browsers. It stores entry names relative to a directory; callers prune it
// to the current listing so a stale name from another folder is never acted
// on. Selection is intentionally name-based so it survives a table refresh
// that rebuilds rows.
type fileSelection struct {
	names map[string]bool
}

func (s *fileSelection) toggle(name string) {
	if s.names == nil {
		s.names = make(map[string]bool)
	}
	if s.names[name] {
		delete(s.names, name)
	} else {
		s.names[name] = true
	}
}

func (s *fileSelection) has(name string) bool {
	return s.names != nil && s.names[name]
}

func (s *fileSelection) count() int {
	return len(s.names)
}

func (s *fileSelection) clear() {
	s.names = make(map[string]bool)
}

// selectAll sets the selection to exactly the given names. If all are already
// selected, it clears the selection instead (toggle behaviour).
func (s *fileSelection) selectAll(names []string) {
	if s.names == nil {
		s.names = make(map[string]bool)
	}
	allSelected := len(names) > 0
	for _, n := range names {
		if !s.names[n] {
			allSelected = false
			break
		}
	}
	if allSelected {
		s.clear()
		return
	}
	for _, n := range names {
		s.names[n] = true
	}
}

// markPrefix returns the display prefix for an entry name.
func (s *fileSelection) markPrefix(name string) string {
	if s.has(name) {
		return "✓ "
	}
	return ""
}
