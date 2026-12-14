package testserver

import "github.com/databricks/databricks-sdk-go/service/oauth2"

// publishedOAuthApps are the published OAuth apps of every account. They are fixtures in
// the shape of the API's apps; the first is the CLI's own OAuth client. The second leaves
// optional fields out.
var publishedOAuthApps = []oauth2.PublishedAppOutput{
	{
		AppId:                "databricks-cli",
		ClientId:             "databricks-cli",
		Description:          "The Databricks CLI",
		IsConfidentialClient: false,
		Name:                 "Databricks CLI",
		RedirectUrls:         []string{"http://localhost:8020"},
		Scopes:               []string{"all-apis", "offline_access"},
		ForceSendFields:      []string{"IsConfidentialClient"},
	},
	{
		AppId:    "sample-app",
		ClientId: "sample-app",
		Name:     "Sample app",
		Scopes:   []string{"sql"},
	},
}

// listPublishedOAuthApps pages through publishedOAuthApps by page_size and page_token.
func listPublishedOAuthApps(req Request) any {
	page, nextPageToken, invalid := pageByOffset(req, publishedOAuthApps, "page_size")
	if invalid != nil {
		return *invalid
	}
	return oauth2.GetPublishedAppsOutput{Apps: page, NextPageToken: nextPageToken}
}
