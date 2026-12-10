package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/insights/ascode"
)

const (
	// kindDashboard and kindSavedQuery are the change kinds the plan uses.
	kindDashboard  = "dashboard"
	kindSavedQuery = "savedQuery"

	insightsAPIPath          = "/api/insights"
	insightsTimeout          = 30 * time.Second
	maxInsightsResponseBytes = 16 << 20
)

// insightsREST talks to /api/insights with the credentials the rest of the CLI uses.
type insightsREST struct {
	base      string
	authorize func(*http.Request)
	http      *http.Client
}

// insightsStatusError is an answer of 400 or above. Its message is the body's error
// field when there is one, else the status line.
type insightsStatusError struct {
	status  int
	message string
}

func (e *insightsStatusError) Error() string { return e.message }

// insightsResponse is a successful answer: its body (read up to the size limit) and its headers.
type insightsResponse struct {
	body   []byte
	header http.Header
}

// insightsOwnership is one ownership record as the server lists it.
type insightsOwnership struct {
	Manager   string `json:"manager"`
	Source    string `json:"source"`
	AppliedAt string `json:"appliedAt"`
}

// insightsCollection is a listing: dashboards or queries, and the records of the managed ones.
type insightsCollection struct {
	Dashboards []json.RawMessage            `json:"dashboards"`
	Queries    []json.RawMessage            `json:"queries"`
	Managed    map[string]insightsOwnership `json:"managed"`
}

func newInsightsREST(cfg *Config) (*insightsREST, error) {
	if cfg.Server == "" {
		return nil, errors.New("server URL is not configured; run 'paprika config init' or use --server")
	}
	return &insightsREST{
		base:      strings.TrimRight(cfg.Server, "/") + insightsAPIPath,
		authorize: insightsAuthorizer(cfg),
		http:      &http.Client{Timeout: insightsTimeout},
	}, nil
}

// insightsAuthorizer attaches the credentials newClient attaches: a bearer token, else
// basic credentials when both a username and a password are set.
func insightsAuthorizer(cfg *Config) func(*http.Request) {
	if cfg.Token != "" {
		header := "Bearer " + cfg.Token
		return func(r *http.Request) { r.Header.Set("Authorization", header) }
	}
	if cfg.Username != "" && cfg.Password != "" {
		header := "Basic " + base64.StdEncoding.EncodeToString([]byte(cfg.Username+":"+cfg.Password))
		return func(r *http.Request) { r.Header.Set("Authorization", header) }
	}
	return nil
}

// call makes one request. An answer of 400 or above is an *insightsStatusError.
func (c *insightsREST) call(ctx context.Context, method, path string, body []byte, header http.Header) (insightsResponse, error) {
	req, err := newInsightsRequest(ctx, method, c.base+path, body, header)
	if err != nil {
		return insightsResponse{}, fmt.Errorf("build %s %s: %w", method, path, err)
	}
	if c.authorize != nil {
		c.authorize(req)
	}
	resp, err := c.http.Do(req) // #nosec G704 -- the base is the operator-configured server, the same one the Connect client uses.
	if err != nil {
		return insightsResponse{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	data, err := readInsightsBody(resp)
	if err != nil {
		return insightsResponse{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return insightsResponse{}, &insightsStatusError{status: resp.StatusCode, message: statusMessage(resp.Status, data)}
	}
	return insightsResponse{body: data, header: resp.Header}, nil
}

func newInsightsRequest(ctx context.Context, method, url string, body []byte, header http.Header) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	for name, values := range header {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// readInsightsBody reads an answer up to the size limit and closes it.
func readInsightsBody(resp *http.Response) ([]byte, error) {
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxInsightsResponseBytes+1))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read response: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close response: %w", closeErr)
	}
	if len(data) > maxInsightsResponseBytes {
		return nil, fmt.Errorf("response exceeds %d MiB", maxInsightsResponseBytes>>20)
	}
	return data, nil
}

// statusMessage is the body's error field when there is one, else the status line.
func statusMessage(status string, data []byte) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil && body.Error != "" {
		return body.Error
	}
	return status
}

// collectionPath is the route of a kind's list.
func collectionPath(kind string) (string, error) {
	switch kind {
	case kindDashboard:
		return "/dashboards", nil
	case kindSavedQuery:
		return "/saved-queries", nil
	}
	return "", fmt.Errorf("unknown kind %q", kind)
}

// documentPath is the route of one document.
func documentPath(kind, id string) (string, error) {
	base, err := collectionPath(kind)
	if err != nil {
		return "", err
	}
	return base + "/" + url.PathEscape(id), nil
}

// remote lists the server's dashboards and saved queries, and reads each one for its
// document and ETag. The ETag is the one a later write must name.
func (c *insightsREST) remote(ctx context.Context) (ascode.Remote, error) {
	dashboards, err := c.collection(ctx, kindDashboard)
	if err != nil {
		return ascode.Remote{}, err
	}
	queries, err := c.collection(ctx, kindSavedQuery)
	if err != nil {
		return ascode.Remote{}, err
	}
	dashboardItems, err := c.readEach(ctx, kindDashboard, dashboards)
	if err != nil {
		return ascode.Remote{}, err
	}
	queryItems, err := c.readEach(ctx, kindSavedQuery, queries)
	if err != nil {
		return ascode.Remote{}, err
	}
	return ascode.Remote{Dashboards: dashboardItems, SavedQueries: queryItems}, nil
}

// collection lists one kind. The listing's documents are read again one at a time, so the
// ETag and the document come from the same answer.
func (c *insightsREST) collection(ctx context.Context, kind string) (insightsListing, error) {
	path, err := collectionPath(kind)
	if err != nil {
		return insightsListing{}, err
	}
	res, err := c.call(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return insightsListing{}, fmt.Errorf("list %s: %w", kind, err)
	}
	var listing insightsCollection
	if err := json.Unmarshal(res.body, &listing); err != nil {
		return insightsListing{}, fmt.Errorf("list %s: decode answer: %w", kind, err)
	}
	documents := listing.Dashboards
	if kind == kindSavedQuery {
		documents = listing.Queries
	}
	return insightsListing{documents: documents, managed: listing.Managed}, nil
}

// insightsListing is a listed kind: the documents the listing carried and the records.
type insightsListing struct {
	documents []json.RawMessage
	managed   map[string]insightsOwnership
}

// readEach reads each listed document with its ETag and its ownership record.
func (c *insightsREST) readEach(ctx context.Context, kind string, listing insightsListing) (map[string]ascode.RemoteItem, error) {
	items := make(map[string]ascode.RemoteItem, len(listing.documents))
	for _, listed := range listing.documents {
		var head struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(listed, &head); err != nil || head.ID == "" {
			return nil, fmt.Errorf("list %s: a document has no id", kind)
		}
		path, err := documentPath(kind, head.ID)
		if err != nil {
			return nil, err
		}
		res, err := c.call(ctx, http.MethodGet, path, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("read %s %s: %w", kind, head.ID, err)
		}
		etag := res.header.Get("ETag")
		if etag == "" {
			return nil, fmt.Errorf("read %s %s: the server sent no ETag", kind, head.ID)
		}
		record := listing.managed[head.ID]
		items[head.ID] = ascode.RemoteItem{Document: res.body, ETag: etag, Manager: record.Manager, Source: record.Source}
	}
	return items, nil
}

// put writes one document. An empty etag creates it (If-None-Match: *), otherwise the write
// names the version it was planned against (If-Match).
func (c *insightsREST) put(ctx context.Context, kind, id string, document json.RawMessage, etag string, managed http.Header) error {
	path, err := documentPath(kind, id)
	if err != nil {
		return err
	}
	header := cloneHeader(managed)
	if etag == "" {
		header.Set("If-None-Match", "*")
	} else {
		header.Set("If-Match", etag)
	}
	if _, err := c.call(ctx, http.MethodPut, path, document, header); err != nil {
		return fmt.Errorf("write %s %s: %w", kind, id, err)
	}
	return nil
}

// delete removes one document, naming the version it was planned against.
func (c *insightsREST) delete(ctx context.Context, kind, id, etag string, managed http.Header) error {
	path, err := documentPath(kind, id)
	if err != nil {
		return err
	}
	header := cloneHeader(managed)
	if etag != "" {
		header.Set("If-Match", etag)
	}
	if _, err := c.call(ctx, http.MethodDelete, path, nil, header); err != nil {
		return fmt.Errorf("delete %s %s: %w", kind, id, err)
	}
	return nil
}

// release removes a document's ownership record. The document stays.
func (c *insightsREST) release(ctx context.Context, kind, id string) error {
	path, err := documentPath(kind, id)
	if err != nil {
		return err
	}
	if _, err := c.call(ctx, http.MethodDelete, path+"/ownership", nil, nil); err != nil {
		return fmt.Errorf("release %s %s: %w", kind, id, err)
	}
	return nil
}

func cloneHeader(managed http.Header) http.Header {
	header := make(http.Header, len(managed))
	for name, values := range managed {
		header[name] = append([]string(nil), values...)
	}
	return header
}
