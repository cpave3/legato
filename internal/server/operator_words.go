package server

import (
	"context"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// ChangeSetHeader is on every call Legato makes for a change set of the Reeve.
// It carries the operator's web token, but the words in it are the Reeve's.
const ChangeSetHeader = "X-Legato-Change-Set"

// operatorContext is the context of a request that brings the operator's own
// words for an agent, marked so (service.WithOperatorWords) unless an agent
// wrote them.
func operatorContext(r *http.Request) context.Context {
	if r.Header.Get(ChangeSetHeader) != "" {
		return r.Context()
	}
	return service.WithOperatorWords(r.Context())
}
