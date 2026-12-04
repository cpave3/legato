package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cpave3/legato/internal/service"
)

// PageService answers the browser extension's sidebar (service.PageService,
// LEG-795).
type PageService interface {
	Page(ctx context.Context, q service.PageQuery) (service.PageView, error)
	Kinds(ctx context.Context) []service.PageKind
	PageFavorites(ctx context.Context) (map[string][]string, error)
	SetPageFavorites(ctx context.Context, kind string, workflows []string) error
}

// SetPages serves /api/page and /api/page-favorites.
func (s *Server) SetPages(pages PageService) { s.pages = pages }

// pageHandler serves GET /api/page?url=<address>[&key=<ticket key>]: what
// the page is, what Legato has for it and the workflows that fit it.
func (s *Server) pageHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.pages == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pages are not available on this server")
			return
		}
		address := r.URL.Query().Get("url")
		if address == "" {
			s.writeError(w, http.StatusBadRequest, "url is required")
			return
		}
		view, err := s.pages.Page(r.Context(), service.PageQuery{
			URL:         address,
			Key:         r.URL.Query().Get("key"),
			Definitions: s.discoverWorkflowsIn(r.Context()).Definitions,
			Presets:     s.repositories(r.Context()),
		})
		switch {
		case errors.Is(err, service.ErrPageUnreadable):
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.showRuns(r.Context(), listedRuns(view.Runs)...)
		s.writeJSON(w, http.StatusOK, view)
	}
}

// pageFavorite is a favourite as the Options page lists it.
type pageFavorite struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Missing is a favourite no workflow of that name is found for now.
	Missing bool `json:"missing,omitempty"`
}

type pageKindFavorites struct {
	service.PageKind
	Favorites []pageFavorite `json:"favorites"`
}

// pageFavoritesHandler serves GET /api/page-favorites: every kind of page
// Legato reads, and any other site with favourites, each with its
// favourite workflows in order.
func (s *Server) pageFavoritesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.pages == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pages are not available on this server")
			return
		}
		favorites, err := s.pages.PageFavorites(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		titles := map[string]string{}
		for _, definition := range s.discoverWorkflowsIn(r.Context()).Definitions {
			titles[definition.Name] = definition.Title
		}
		out := listedFavorites(s.pages.Kinds(r.Context()), favorites, titles)
		s.writeJSON(w, http.StatusOK, map[string]any{"kinds": out})
	}
}

// pageKindFavoritesHandler serves PUT /api/page-favorites/{kind}
// {workflows}: the kind's favourite workflows, in order, in place of its
// list.
func (s *Server) pageKindFavoritesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.pages == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pages are not available on this server")
			return
		}
		var body struct {
			Workflows []string `json:"workflows"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.writeError(w, http.StatusBadRequest, `want {"workflows": ["…"]}`)
			return
		}
		if body.Workflows == nil {
			body.Workflows = []string{}
		}
		kind := r.PathValue("kind")
		err := s.pages.SetPageFavorites(r.Context(), kind, body.Workflows)
		switch {
		case errors.Is(err, service.ErrPageFavoritesInvalid):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "workflows": body.Workflows})
		}
	}
}

// listedFavorites is every kind with its favourites, titled: the kinds
// Legato reads, then any other site that has favourites. A favourite with
// no workflow of its name now is marked missing.
func listedFavorites(kinds []service.PageKind, favorites map[string][]string, titles map[string]string) []pageKindFavorites {
	known := map[string]bool{}
	for _, kind := range kinds {
		known[kind.ID] = true
	}
	for kind := range favorites {
		if !known[kind] {
			site := strings.TrimPrefix(kind, "site:")
			kinds = append(kinds, service.PageKind{ID: kind, Site: site, Label: "Page", Plural: site})
			known[kind] = true
		}
	}
	out := make([]pageKindFavorites, 0, len(kinds))
	for _, kind := range kinds {
		listed := pageKindFavorites{PageKind: kind, Favorites: []pageFavorite{}}
		for _, name := range favorites[kind.ID] {
			title, ok := titles[name]
			if !ok {
				title = name
			}
			listed.Favorites = append(listed.Favorites, pageFavorite{Name: name, Title: title, Missing: !ok})
		}
		out = append(out, listed)
	}
	return out
}
