package main

import (
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// pagesFor answers the browser extension's sidebar (LEG-795) from db:
// ticket providers' pages are read with the sites the sync service reports,
// and a pull request's page shows the review loop that holds it.
func pagesFor(db *store.Store, sync service.SyncService) *service.PageService {
	var providers service.TicketProviderLister
	if lister, ok := sync.(service.TicketProviderLister); ok {
		providers = lister
	}
	pages := service.NewPageService(db, providers)
	pages.SetReviewLoops(service.NewReviewLoopLookup(db))
	return pages
}
