package agent

// SetMaxMailToWorkBytes sets work_from_mail's size limit for a test; the returned func restores it.
func SetMaxMailToWorkBytes(n int) func() {
	old := maxMailToWorkBytes
	maxMailToWorkBytes = n
	return func() { maxMailToWorkBytes = old }
}

// SetOAuthAppIssuer points a registered OAuth app at a test issuer; the returned func restores it.
func SetOAuthAppIssuer(appID, issuer string) func() {
	app := oauthAppByID(appID)
	old := app.Issuer
	app.Issuer = issuer
	return func() { app.Issuer = old }
}

// SetCatalogServerURL points a catalog entry's only server at a test server; the returned func restores it.
func SetCatalogServerURL(catalogID, url string) func() {
	entry := CatalogEntryOf(catalogID)
	old := entry.Servers[0].URL
	entry.Servers[0].URL = url
	return func() { entry.Servers[0].URL = old }
}

// SetGoogleAPIBase sends every Google API host of the Google tool sets to base; the returned func restores it.
func SetGoogleAPIBase(base string) func() {
	old := googleAPIBase
	googleAPIBase = func(string) string { return base }
	return func() { googleAPIBase = old }
}
