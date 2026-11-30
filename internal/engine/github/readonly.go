package github

import (
	"errors"
	"fmt"
	"net/http"
)

var ErrReadOnlyViolation = errors.New("GitHub client is read-only")

type readOnlyTransport struct {
	underlying http.RoundTripper
}

// NewReadOnlyTransport rejects every request before network dispatch but a
// GET and the status read: a GraphQL query whose document is, exactly, one of
// readQueries.
func NewReadOnlyTransport(underlying http.RoundTripper) http.RoundTripper {
	if underlying == nil {
		underlying = http.DefaultTransport
	}
	return &readOnlyTransport{underlying: underlying}
}

func (t *readOnlyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != http.MethodGet && !statusRead(request) {
		return nil, fmt.Errorf("%w: rejected %s request", ErrReadOnlyViolation, request.Method)
	}
	return t.underlying.RoundTrip(request)
}
