package domain

// In is the test of an object's project being project or shared, for EnvironmentRef and WindowRef.
func In(project string) func(string) bool {
	return func(objProject string) bool { return UsableIn(objProject, project) }
}
