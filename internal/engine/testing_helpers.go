package engine

// SetBaseURL overrides the base URL for testing purposes.
//
// It is defined in a separate file (rather than fofa.go) so that test-only
// helpers stay isolated from the adapter implementation.
func (f *FofaAdapter) SetBaseURL(url string) {
	f.baseURL = url
}
