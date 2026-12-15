package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

type pageProviders []service.TicketProviderInfo

func (p pageProviders) TicketProviders(context.Context) []service.TicketProviderInfo { return p }

func pageServer(t *testing.T) *Server {
	t.Helper()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	srv.SetPages(service.NewPageService(storetest.New(t), pageProviders{{Name: "jira", Label: "Jira", WebOrigin: "https://acme.atlassian.net", KeyPattern: service.JiraKeyPattern}}))
	return srv
}

func pageRequest(t *testing.T, srv *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestThePageEndpointReadsAnAddress(t *testing.T) {
	t.Parallel()
	srv := pageServer(t)
	rec := pageRequest(t, srv, http.MethodGet, "/api/page?url="+"https%3A%2F%2Fgithub.com%2Fcpave3%2Flegato%2Fpull%2F567", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var view service.PageView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Kind.ID != "github.pr" || view.ID != "cpave3/legato #567" || view.Runs == nil || view.Workflows == nil || view.Favorites == nil {
		t.Fatalf("view = %+v", view)
	}
	if rec := pageRequest(t, srv, http.MethodGet, "/api/page", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("no url: %d", rec.Code)
	}
	if rec := pageRequest(t, srv, http.MethodGet, "/api/page?url=chrome%3A%2F%2Fextensions", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("a browser page: %d", rec.Code)
	}
}

func TestPageFavoritesAreSetPerKindAndListedWithEveryKind(t *testing.T) {
	t.Parallel()
	srv := pageServer(t)
	if rec := pageRequest(t, srv, http.MethodPut, "/api/page-favorites/github.pr", `{"workflows": ["review-loop", "gone"]}`); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if rec := pageRequest(t, srv, http.MethodPut, "/api/page-favorites/site:localhost:5173", `{"workflows": ["refine"]}`); rec.Code != http.StatusOK {
		t.Fatalf("put a site: %d %s", rec.Code, rec.Body)
	}
	if rec := pageRequest(t, srv, http.MethodPut, "/api/page-favorites/github.pr", `{"workflows": ["a", "a"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("twice: %d %s", rec.Code, rec.Body)
	}
	rec := pageRequest(t, srv, http.MethodGet, "/api/page-favorites", "")
	var listed struct {
		Kinds []struct {
			ID        string `json:"id"`
			Site      string `json:"site"`
			Favorites []struct {
				Name    string `json:"name"`
				Missing bool   `json:"missing"`
			} `json:"favorites"`
		} `json:"kinds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, kind := range listed.Kinds {
		ids = append(ids, kind.ID)
	}
	if strings.Join(ids, ",") != "github.pr,github.issue,github.repo,jira.issue,confluence.page,site:localhost:5173" {
		t.Fatalf("kinds = %v", ids)
	}
	pr := listed.Kinds[0].Favorites
	// This server finds no workflows, so each favourite is missing.
	if len(pr) != 2 || pr[0].Name != "review-loop" || !pr[1].Missing {
		t.Fatalf("github.pr favourites = %+v", pr)
	}
	if listed.Kinds[5].Site != "localhost:5173" {
		t.Fatalf("site kind = %+v", listed.Kinds[5])
	}
}
