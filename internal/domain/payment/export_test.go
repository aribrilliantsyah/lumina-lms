package payment

// SetUnsplashURL points the Unsplash client at url and returns a restore func (tests only).
func SetUnsplashURL(url string) func() {
	old := unsplashBaseURL
	unsplashBaseURL = url
	return func() { unsplashBaseURL = old }
}
