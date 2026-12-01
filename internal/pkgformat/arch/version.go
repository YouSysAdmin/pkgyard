package arch

// CompareVersions orders two pacman versions as pacman does, see VerCmp.
func (Format) CompareVersions(a, b string) int { return VerCmp(a, b) }
