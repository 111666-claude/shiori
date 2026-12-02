package handlers

import (
	api_v1 "github.com/go-shiori/shiori/internal/http/handlers/api/v1"
)

// HandleExportBookmarks is the authenticated Netscape HTML export handler.
// The canonical implementation lives in the API v1 package because the export
// endpoint is part of the v1 bookmark API; this alias exposes it from the
// legacy handlers package for the /api/bookmarks/export route and for tests
// and callers that depend on the root handlers package.
var HandleExportBookmarks = api_v1.HandleExportBookmarks
