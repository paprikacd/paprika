package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	clientTimeout    = 30 * time.Second
	maxResponseBytes = 16 << 20

	headerManagedBy     = "Paprika-Managed-By"
	headerManagedSource = "Paprika-Managed-Source"
	headerManagedAdopt  = "Paprika-Managed-Adopt"
	headerManagedAt     = "Paprika-Managed-At"
	managerTerraform    = "terraform"

	apiInsightsPath = "/api/insights/"
)

// client talks to the Insights routes of the API server. It never puts a credential in an error or a log line.
type client struct {
	endpoint string
	creds    credentials
	source   string
	http     *http.Client
}

func newClient(endpoint string, creds credentials, source string) *client {
	return &client{
		endpoint: strings.TrimRight(endpoint, "/"),
		creds:    creds,
		source:   source,
		http:     &http.Client{Timeout: clientTimeout},
	}
}

// apiResponse is a response whose body has been read in full, up to the response limit.
type apiResponse struct {
	status int
	header http.Header
	body   []byte
}

// writeOptions are the preconditions and ownership choice of a write.
type writeOptions struct {
	ifMatch     string
	ifNoneMatch string
	adopt       bool
}

// do sends one request. Headers are added on top of the authorization header.
func (c *client) do(ctx context.Context, method, path string, header map[string]string, body []byte) (*apiResponse, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, reader)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.authorize(req)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: the request failed: %w", method, path, err)
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("%s %s: reading the response failed: %w", method, path, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("%s %s: closing the response failed: %w", method, path, closeErr)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("%s %s: the response is larger than 16 MiB", method, path)
	}
	return &apiResponse{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

// authorize sets the sign-in on a request: the bearer token, else the basic credentials, else nothing.
func (c *client) authorize(req *http.Request) {
	switch {
	case c.creds.token != "":
		req.Header.Set("Authorization", "Bearer "+c.creds.token)
	case c.creds.username != "" && c.creds.password != "":
		req.SetBasicAuth(c.creds.username, c.creds.password)
	}
}

// documentPath is the route of one dashboard or saved query.
func documentPath(collection, id string) string {
	return apiInsightsPath + collection + "/" + url.PathEscape(id)
}

// ownershipHeaders names this configuration as the manager of what it writes.
func (c *client) ownershipHeaders(adopt bool) map[string]string {
	h := map[string]string{headerManagedBy: managerTerraform, headerManagedSource: c.source}
	if adopt {
		h[headerManagedAdopt] = "true"
	}
	return h
}

func (c *client) get(ctx context.Context, collection, id string) (*apiResponse, error) {
	return c.do(ctx, http.MethodGet, documentPath(collection, id), nil, nil)
}

func (c *client) put(ctx context.Context, collection, id string, body []byte, opts writeOptions) (*apiResponse, error) {
	header := c.ownershipHeaders(opts.adopt)
	if opts.ifMatch != "" {
		header["If-Match"] = opts.ifMatch
	}
	if opts.ifNoneMatch != "" {
		header["If-None-Match"] = opts.ifNoneMatch
	}
	return c.do(ctx, http.MethodPut, documentPath(collection, id), header, body)
}

func (c *client) delete(ctx context.Context, collection, id, ifMatch string, adopt bool) (*apiResponse, error) {
	header := c.ownershipHeaders(adopt)
	if ifMatch != "" {
		header["If-Match"] = ifMatch
	}
	return c.do(ctx, http.MethodDelete, documentPath(collection, id), header, nil)
}

// serverError is the text the server gives with a refusal: its error field, or the status when it gives none.
func serverError(resp *apiResponse) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(resp.body, &body) == nil && body.Error != "" {
		return body.Error
	}
	return fmt.Sprintf("the server answered HTTP %d", resp.status)
}
