// Package manticore reads usage from a Manticore instance: how many tokens
// the Clients it records have used. It reads the instance's dashboard API,
// which needs no key; reporting usage to an instance is the Claude Code
// usage mod's job, not this package's.
package manticore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// requestTimeout bounds one request. Usage is shown beside live work, so a
// slow instance is treated as one that did not answer.
const requestTimeout = 5 * time.Second

// Client reads usage from one Manticore instance.
type Client struct {
	baseURL string
	http    *http.Client
}

// New returns a client for the instance at baseURL ("http://host:3456").
func New(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: requestTimeout},
	}
}

// Summary is the usage an instance recorded over a span of time. PromptTokens
// counts the whole of each prompt, the part read from a cache included.
type Summary struct {
	Requests         int
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
}

// Bucket is the usage of one hour.
type Bucket struct {
	Start            time.Time
	Requests         int
	PromptTokens     int64
	CompletionTokens int64
}

// Tokens is every token of the hour, in and out.
func (b Bucket) Tokens() int64 { return b.PromptTokens + b.CompletionTokens }

// Summary returns the usage recorded since a time.
func (c *Client) Summary(ctx context.Context, since time.Time) (Summary, error) {
	var body struct {
		TotalRequests         int   `json:"totalRequests"`
		TotalPromptTokens     int64 `json:"totalPromptTokens"`
		TotalCompletionTokens int64 `json:"totalCompletionTokens"`
		TotalTokens           int64 `json:"totalTokens"`
	}
	if err := c.get(ctx, "/api/dashboard/summary", url.Values{"startDate": {utc(since)}}, &body); err != nil {
		return Summary{}, err
	}
	return Summary{
		Requests:         body.TotalRequests,
		PromptTokens:     body.TotalPromptTokens,
		CompletionTokens: body.TotalCompletionTokens,
		TotalTokens:      body.TotalTokens,
	}, nil
}

// Hourly returns the usage of each hour since a time, oldest first. An hour
// with no requests has no bucket.
func (c *Client) Hourly(ctx context.Context, since time.Time) ([]Bucket, error) {
	var body []struct {
		BucketStart      time.Time `json:"bucketStart"`
		Requests         int       `json:"requests"`
		PromptTokens     int64     `json:"promptTokens"`
		CompletionTokens int64     `json:"completionTokens"`
	}
	query := url.Values{"bucket": {"hour"}, "startDate": {utc(since)}}
	if err := c.get(ctx, "/api/dashboard/time-series", query, &body); err != nil {
		return nil, err
	}
	buckets := make([]Bucket, len(body))
	for i, point := range body {
		buckets[i] = Bucket{
			Start:            point.BucketStart.UTC(),
			Requests:         point.Requests,
			PromptTokens:     point.PromptTokens,
			CompletionTokens: point.CompletionTokens,
		}
	}
	return buckets, nil
}

// Request is one request an instance served, and the upstream it went to.
type Request struct {
	At               time.Time
	Model            string
	Upstream         string
	PromptTokens     int64
	CompletionTokens int64
}

const (
	requestsPage = 200
	// requestsPages bounds one read: newer requests come first.
	requestsPages = 50
)

// Requests returns the requests an instance served in a span of time, newest
// first, at most 10,000. A count the upstream did not give is 0.
func (c *Client) Requests(ctx context.Context, from, to time.Time) ([]Request, error) {
	var out []Request
	for page, seen := 1, 0; page <= requestsPages; page++ {
		var body struct {
			Items []struct {
				CreatedAt        time.Time `json:"createdAt"`
				ModelID          string    `json:"modelId"`
				UpstreamName     string    `json:"upstreamName"`
				Status           string    `json:"status"`
				PromptTokens     int64     `json:"promptTokens"`
				CompletionTokens int64     `json:"completionTokens"`
			} `json:"items"`
			Total int `json:"total"`
		}
		query := url.Values{"page": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(requestsPage)}, "sortBy": {"createdAt"}, "sortDir": {"desc"},
			"startDate": {utc(from)}, "endDate": {utc(to)}}
		if err := c.get(ctx, "/api/dashboard/events", query, &body); err != nil {
			return nil, err
		}
		for _, item := range body.Items {
			if item.Status == "success" && item.UpstreamName != "" {
				out = append(out, Request{At: item.CreatedAt.UTC(), Model: item.ModelID, Upstream: item.UpstreamName,
					PromptTokens: item.PromptTokens, CompletionTokens: item.CompletionTokens})
			}
		}
		if seen += len(body.Items); len(body.Items) == 0 || seen >= body.Total {
			break
		}
	}
	return out, nil
}

// utc writes a time the way Manticore accepts one: in UTC, to the second.
func utc(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func (c *Client) get(ctx context.Context, path string, query url.Values, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("manticore: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("manticore: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("manticore: %s answered %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("manticore: read %s: %w", path, err)
	}
	return nil
}
