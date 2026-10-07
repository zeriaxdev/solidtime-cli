package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client talks to a solidtime instance. Routes are /v1/organizations/... (plural);
// the openapi.json published in the solidtime repo is stale on this point.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
	// sleep is swapped out in tests so rate-limit retries do not slow the suite.
	sleep func(time.Duration)
}

func newClient(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
		sleep:   time.Sleep,
	}
}

// APIError is a non-2xx answer from solidtime. It keeps the status code and
// Laravel's per-field validation messages so callers can act on them and users
// can see exactly which value was rejected. It never contains the token.
type APIError struct {
	Status  int
	Method  string
	Path    string
	Key     string              // solidtime's own error key, e.g. "overlapping_time_entry"
	Message string              // human-readable message from the server
	Fields  map[string][]string // Laravel validation errors, keyed by field
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d on %s %s: %s", e.Status, e.Method, e.Path, e.Message)
	if len(e.Fields) > 0 {
		names := make([]string, 0, len(e.Fields))
		for name := range e.Fields {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(&b, "\n  %s: %s", name, strings.Join(e.Fields[name], " "))
		}
	}
	return b.String()
}

// isNotFound reports whether an error was a 404 from the API.
func isNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// parseAPIError reads both error shapes solidtime produces: Laravel validation
// ({message, errors}) and solidtime's ApiException ({error, key, message}).
func parseAPIError(status int, method, path string, body []byte) *APIError {
	apiErr := &APIError{Status: status, Method: method, Path: path}
	parsed := struct {
		Message string              `json:"message"`
		Key     string              `json:"key"`
		Errors  map[string][]string `json:"errors"`
	}{}
	if err := json.Unmarshal(body, &parsed); err == nil && (parsed.Message != "" || parsed.Key != "") {
		apiErr.Message, apiErr.Key, apiErr.Fields = parsed.Message, parsed.Key, parsed.Errors
	} else {
		apiErr.Message = strings.TrimSpace(string(body))
		if len(apiErr.Message) > 300 {
			apiErr.Message = apiErr.Message[:300] + "…"
		}
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(status)
	}
	return apiErr
}

// maxRetries bounds how often a rate-limited request is retried. Solidtime's
// default limit is 200 requests a minute, which only bulk work gets near.
const maxRetries = 3

// do performs one API request and returns the raw response body. A 429 is
// retried after the server's Retry-After, a few times at most.
func (c *Client) do(method, path string, query url.Values, body any) ([]byte, error) {
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}

	for attempt := 0; ; attempt++ {
		req, err := http.NewRequest(method, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "solidtime-cli/"+version)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		res, err := c.http.Do(req)
		if err != nil {
			// The cause names the host, never the Authorization header.
			return nil, fmt.Errorf("cannot reach %s: %w", c.baseURL, errors.Unwrap(err))
		}
		responseBody, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return nil, err
		}

		if res.StatusCode == http.StatusTooManyRequests && attempt < maxRetries {
			wait := 2 * time.Second
			if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 {
				wait = time.Duration(seconds) * time.Second
			}
			fmt.Fprintf(os.Stderr, "solidtime: rate limited, retrying in %s\n", wait)
			c.sleep(wait)
			continue
		}
		if res.StatusCode < 200 || res.StatusCode > 299 {
			return nil, parseAPIError(res.StatusCode, method, path, responseBody)
		}
		return responseBody, nil
	}
}

// decodeData unmarshals the "data" envelope every v1 resource is wrapped in.
func decodeData(body []byte, out any) error {
	envelope := struct {
		Data json.RawMessage `json:"data"`
	}{}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("unexpected response from solidtime: %w", err)
	}
	return json.Unmarshal(envelope.Data, out)
}

func (c *Client) get(path string, query url.Values, out any) error {
	body, err := c.do(http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	return decodeData(body, out)
}

// send performs a write request. out may be nil when the response is not needed.
func (c *Client) send(method, path string, body, out any) error {
	responseBody, err := c.do(method, path, nil, body)
	if err != nil || out == nil {
		return err
	}
	return decodeData(responseBody, out)
}

// maxPages stops a misbehaving server from looping a paginated fetch forever.
const maxPages = 1000

// listAll fetches every page of a Laravel-paginated collection (projects,
// clients, tasks, tags). These ignore `limit` and serve a fixed page size, 15 by
// default, so reading only the first page silently drops data.
func listAll[T any](c *Client, path string, query url.Values) ([]T, error) {
	var all []T
	for page := 1; page <= maxPages; page++ {
		params := url.Values{}
		for key, values := range query {
			params[key] = values
		}
		params.Set("page", strconv.Itoa(page))

		body, err := c.do(http.MethodGet, path, params, nil)
		if err != nil {
			return nil, err
		}
		envelope := struct {
			Data []T `json:"data"`
			Meta struct {
				LastPage int `json:"last_page"`
			} `json:"meta"`
		}{}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("unexpected response from solidtime: %w", err)
		}
		all = append(all, envelope.Data...)
		if len(envelope.Data) == 0 || page >= envelope.Meta.LastPage {
			return all, nil
		}
	}
	return nil, fmt.Errorf("%s returned more than %d pages", path, maxPages)
}

// timeEntryPageSize is the most GET /time-entries serves per request.
const timeEntryPageSize = 500

// timeEntries fetches every entry matching query. Unlike the other collections
// this endpoint pages by limit/offset and reports meta.total.
func (c *Client) timeEntries(orgID string, query url.Values) ([]TimeEntry, error) {
	var all []TimeEntry
	for page := 0; page < maxPages; page++ {
		params := url.Values{}
		for key, values := range query {
			params[key] = values
		}
		params.Set("limit", strconv.Itoa(timeEntryPageSize))
		params.Set("offset", strconv.Itoa(len(all)))

		body, err := c.do(http.MethodGet, "/v1/organizations/"+orgID+"/time-entries", params, nil)
		if err != nil {
			return nil, err
		}
		envelope := struct {
			Data []TimeEntry `json:"data"`
			Meta struct {
				Total int `json:"total"`
			} `json:"meta"`
		}{}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("unexpected response from solidtime: %w", err)
		}
		all = append(all, envelope.Data...)
		if len(envelope.Data) < timeEntryPageSize || len(all) >= envelope.Meta.Total {
			return all, nil
		}
	}
	return nil, fmt.Errorf("time entry listing returned more than %d pages", maxPages)
}

// aggregateExport asks solidtime to render a report itself and returns the
// temporary download URL it replies with. Unlike every other endpoint the
// payload is not wrapped in a "data" envelope.
func (c *Client) aggregateExport(orgID string, params url.Values) (string, error) {
	body, err := c.do(http.MethodGet, "/v1/organizations/"+orgID+"/time-entries/aggregate/export", params, nil)
	if err != nil {
		return "", err
	}
	parsed := struct {
		DownloadURL string `json:"download_url"`
	}{}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("decoding export response: %w", err)
	}
	if parsed.DownloadURL == "" {
		return "", fmt.Errorf("solidtime returned no download URL")
	}
	return parsed.DownloadURL, nil
}

// download saves a URL to disk. The export URL is pre-signed and short-lived,
// so it carries no Authorization header of its own.
func (c *Client) download(rawURL, path string) error {
	res, err := c.http.Get(rawURL)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading export: %s", res.Status)
	}

	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(file, res.Body)
	return err
}

func (c *Client) memberships() ([]Membership, error) {
	var out []Membership
	err := c.get("/v1/users/me/memberships", nil, &out)
	return out, err
}

func (c *Client) organization(orgID string) (Organization, error) {
	var out Organization
	err := c.get("/v1/organizations/"+orgID, nil, &out)
	return out, err
}

// projects returns active and archived projects; callers decide which they want.
func (c *Client) projects(orgID string) ([]Project, error) {
	return listAll[Project](c, "/v1/organizations/"+orgID+"/projects", url.Values{"archived": {"all"}})
}

func (c *Client) tasks(orgID string) ([]Task, error) {
	return listAll[Task](c, "/v1/organizations/"+orgID+"/tasks", nil)
}

// named fetches an id/name collection: clients or tags.
func (c *Client) named(orgID, collection string) ([]Named, error) {
	query := url.Values{}
	if collection == "clients" {
		query.Set("archived", "all")
	}
	return listAll[Named](c, "/v1/organizations/"+orgID+"/"+collection, query)
}

func (c *Client) aggregate(orgID string, params url.Values) (Aggregate, error) {
	var out Aggregate
	err := c.get("/v1/organizations/"+orgID+"/time-entries/aggregate", params, &out)
	return out, err
}

func (c *Client) me() (User, error) {
	var out User
	err := c.get("/v1/users/me", nil, &out)
	return out, err
}

// activeEntry returns the running timer, or nil when nothing is running.
//
// Solidtime answers 404 rather than a null payload when no timer is running, so
// that case has to be read as "idle" instead of propagated as a failure.
func (c *Client) activeEntry() (*TimeEntry, error) {
	var out *TimeEntry
	if err := c.get("/v1/users/me/time-entries/active", nil, &out); err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

func (c *Client) createEntry(orgID string, entry map[string]any) (TimeEntry, error) {
	var out TimeEntry
	err := c.send(http.MethodPost, "/v1/organizations/"+orgID+"/time-entries", entry, &out)
	return out, err
}

// updateEntry sends a partial update: only the keys present in changes are touched.
func (c *Client) updateEntry(orgID, entryID string, changes map[string]any) (TimeEntry, error) {
	var out TimeEntry
	err := c.send(http.MethodPut, "/v1/organizations/"+orgID+"/time-entries/"+url.PathEscape(entryID), changes, &out)
	return out, err
}

// stopEntry sets an end time on a running entry.
func (c *Client) stopEntry(orgID, entryID string, end time.Time) (TimeEntry, error) {
	return c.updateEntry(orgID, entryID, map[string]any{"end": end.UTC().Format(apiTimeFormat)})
}

func (c *Client) deleteEntry(orgID, entryID string) error {
	_, err := c.do(http.MethodDelete, "/v1/organizations/"+orgID+"/time-entries/"+url.PathEscape(entryID), nil, nil)
	return err
}

// BulkResult is what both bulk endpoints answer with, always as HTTP 200: the
// ids that were changed and the ones that were not. A non-empty Error list is a
// partial failure, not something to ignore.
type BulkResult struct {
	Success []string `json:"success"`
	Error   []string `json:"error"`
}

// bulkChunk keeps bulk request URLs (ids travel in the query for deletes) well
// under common proxy limits.
const bulkChunk = 50

func (c *Client) updateEntries(orgID string, ids []string, changes map[string]any) (BulkResult, error) {
	var total BulkResult
	for start := 0; start < len(ids); start += bulkChunk {
		chunk := ids[start:min(start+bulkChunk, len(ids))]
		body, err := c.do(http.MethodPatch, "/v1/organizations/"+orgID+"/time-entries", nil,
			map[string]any{"ids": chunk, "changes": changes})
		if err != nil {
			return total, err
		}
		var result BulkResult
		if err := json.Unmarshal(body, &result); err != nil {
			return total, fmt.Errorf("unexpected response from solidtime: %w", err)
		}
		total.Success = append(total.Success, result.Success...)
		total.Error = append(total.Error, result.Error...)
	}
	return total, nil
}

func (c *Client) deleteEntries(orgID string, ids []string) (BulkResult, error) {
	var total BulkResult
	for start := 0; start < len(ids); start += bulkChunk {
		chunk := ids[start:min(start+bulkChunk, len(ids))]
		body, err := c.do(http.MethodDelete, "/v1/organizations/"+orgID+"/time-entries",
			url.Values{"ids[]": chunk}, nil)
		if err != nil {
			return total, err
		}
		var result BulkResult
		if err := json.Unmarshal(body, &result); err != nil {
			return total, fmt.Errorf("unexpected response from solidtime: %w", err)
		}
		total.Success = append(total.Success, result.Success...)
		total.Error = append(total.Error, result.Error...)
	}
	return total, nil
}

// findMembership returns your membership in orgID, which carries your member id
// and role. Using it instead of GET /members matters: Employees may not list
// members, but everyone may read their own memberships.
func findMembership(memberships []Membership, orgID string) (Membership, error) {
	for _, membership := range memberships {
		if membership.Organization.ID == orgID {
			return membership, nil
		}
	}
	return Membership{}, notFoundf("you are not a member of organization %s; run 'solidtime orgs' to list yours", orgID)
}

// resolveOrg returns the configured org, or the only membership if there is exactly one.
func resolveOrg(memberships []Membership, configured string) (string, error) {
	if configured != "" {
		return configured, nil
	}
	if len(memberships) == 1 {
		return memberships[0].Organization.ID, nil
	}
	if len(memberships) == 0 {
		return "", fmt.Errorf("your account has no organization memberships")
	}
	return "", usageErrorf("you belong to %d organizations: set default_org with 'solidtime config set default_org <id>' or SOLIDTIME_ORG; 'solidtime orgs' lists them", len(memberships))
}
