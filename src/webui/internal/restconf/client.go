// SPDX-License-Identifier: MIT

package restconf

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

// Credentials holds username/password for Basic Auth.
// Stored in request contexts by the auth middleware.
type Credentials struct {
	Username string
	Password string
}

type ctxKey struct{}

// ContextWithCredentials returns a child context carrying creds.
func ContextWithCredentials(ctx context.Context, c Credentials) context.Context {
	return context.WithValue(ctx, ctxKey{}, c)
}

// CredentialsFromContext extracts credentials set by the auth middleware.
func CredentialsFromContext(ctx context.Context) Credentials {
	c, _ := ctx.Value(ctxKey{}).(Credentials)
	return c
}

// Client talks to the rousette RESTCONF server.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a RESTCONF client pointing at baseURL
// (e.g. "https://192.168.1.1/restconf" or "https://127.0.0.1/restconf").
// When insecureTLS is true, TLS certificate verification is disabled.
func NewClient(baseURL string, insecureTLS bool) *Client {
	var tlsConfig *tls.Config
	if insecureTLS {
		tlsConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &Client{
		baseURL: strings.TrimRight(escapeZoneID(baseURL), "/"),
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: tlsConfig,
			},
		},
	}
}

// checkPath rejects a resource path that would not stay inside the RESTCONF
// tree once the proxy normalises it. Handlers pass some paths straight from
// the query string, so a ".." segment, a query or fragment, or a raw control
// character must not reach the wire.
func checkPath(path string) error {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return fmt.Errorf("restconf: invalid path %q", path)
	}
	for _, r := range path {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("restconf: invalid path %q", path)
		}
	}
	// The proxy decodes before it normalises, so "%2e%2e" is a ".." too
	dec, err := url.PathUnescape(path)
	if err != nil {
		return fmt.Errorf("restconf: invalid path %q", path)
	}
	for _, seg := range strings.Split(dec, "/") {
		if seg == ".." || seg == "." {
			return fmt.Errorf("restconf: invalid path %q", path)
		}
	}
	return nil
}

// doRequest builds and executes an HTTP request against the RESTCONF server,
// setting Accept and Basic Auth from the context. The caller must close Body.
func (c *Client) doRequest(ctx context.Context, method, path string, query url.Values) (*http.Response, error) {
	return c.Do(ctx, method, path, query.Encode(), nil)
}

// Do sends a request as is and hands back the response, whatever its
// status, for a caller that relays RESTCONF rather than uses it.  The
// caller closes the body.
func (c *Client) Do(ctx context.Context, method, path, rawQuery string, body []byte) (*http.Response, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	u := c.baseURL + path
	if rawQuery != "" {
		u += "?" + rawQuery
	}
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/yang-data+json")
	if len(body) > 0 || method == http.MethodPost {
		req.Header.Set("Content-Type", "application/yang-data+json")
	}
	creds := CredentialsFromContext(ctx)
	req.SetBasicAuth(creds.Username, creds.Password)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("restconf request failed: %w", err)
	}
	return resp, nil
}

// Get fetches a RESTCONF resource, decoding the JSON response into target.
// User credentials are taken from the request context (set by auth middleware).
// Get sends a GET request and decodes the JSON response into target.
//
// NOTE: deep-path GETs (keyed list entries, nested containers) return the
// requested node nested under its full parent path, not bare as the RFC
// 8040 examples may suggest.  Wrapper structs must model the nesting from
// the top-level container down, or the decode silently matches nothing.
// A wrapper that misses the top level is logged, see shapeMismatch.  One
// that is right there and wrong further down is not: its reply looks the
// same as that of a node which holds nothing the wrapper reads.
func (c *Client) Get(ctx context.Context, path string, target any) error {
	return c.get(ctx, path, nil, target)
}

// GetAll is Get with every default value filled in.
func (c *Client) GetAll(ctx context.Context, path string, target any) error {
	return c.get(ctx, path, url.Values{"with-defaults": {"report-all"}}, target)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, target any) error {
	resp, err := c.doRequest(ctx, http.MethodGet, path, query)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return parseError(resp)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return err
	}
	if shapeMismatch(data, target) {
		log.Printf("restconf: GET %s decoded to zero %T, wrapper shape mismatch?", path, target)
	}
	return nil
}

// shapeMismatch is the tripwire for the nesting trap described at Get:
// content arrived, the wrapper took none of it, and the wrapper does not
// model any of the top-level members of the reply.  A reply whose top
// level the wrapper does model is a node that exists but holds nothing
// the caller reads, an empty list for one, and is not a mismatch.
func shapeMismatch(data []byte, target any) bool {
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Pointer || !v.Elem().IsZero() {
		return false
	}
	var reply map[string]json.RawMessage
	if json.Unmarshal(data, &reply) != nil || len(reply) == 0 {
		return false
	}
	t := v.Elem().Type()
	if t.Kind() != reflect.Struct {
		return true
	}
	for key := range reply {
		if models(t, key) {
			return false
		}
	}
	return true
}

// models reports whether a struct of type t has a field for the JSON
// member key, by the rules of encoding/json: the fields of an embedded
// struct count as its own, unexported fields and those tagged "-" do
// not, and names match without regard to case.
func models(t reflect.Type, key string) bool {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				if models(ft, key) {
					return true
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// Post sends a POST request to a RESTCONF RPC endpoint.
// Used for operations like system-restart that return no body.
func (c *Client) Post(ctx context.Context, path string) error {
	resp, err := c.doRequest(ctx, http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// PostJSON sends a POST request with a JSON body to a RESTCONF RPC endpoint.
// Used for RPCs that require input parameters (e.g. install-bundle).
func (c *Client) PostJSON(ctx context.Context, path string, body any) error {
	return c.writeJSON(ctx, http.MethodPost, path, body)
}

// CallRPC invokes a RESTCONF operation and decodes its output into output,
// nil for an operation without one.  input, when not nil, is sent as the
// operation's input container.  Only the context's deadline bounds the
// call, not the client's timeout for plain requests; support-collect runs
// for up to a minute.
func (c *Client) CallRPC(ctx context.Context, path string, input, output any) error {
	if err := checkPath(path); err != nil {
		return err
	}
	var body io.Reader
	if input != nil {
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(input); err != nil {
			return fmt.Errorf("encoding request body: %w", err)
		}
		body = &buf
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, body)
	if err != nil {
		return err
	}
	// Required by rousette on every POST, body or not
	req.Header.Set("Content-Type", "application/yang-data+json")
	req.Header.Set("Accept", "application/yang-data+json")
	creds := CredentialsFromContext(ctx)
	req.SetBasicAuth(creds.Username, creds.Password)

	hc := *c.httpClient
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("restconf request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	if output == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(output)
}

// Put replaces a RESTCONF config resource with the given value.
func (c *Client) Put(ctx context.Context, path string, body any) error {
	return c.writeJSON(ctx, http.MethodPut, path, body)
}

// Patch merges the given value into a RESTCONF config resource.
func (c *Client) Patch(ctx context.Context, path string, body any) error {
	return c.writeJSON(ctx, http.MethodPatch, path, body)
}

// Delete removes a RESTCONF config resource.
func (c *Client) Delete(ctx context.Context, path string) error {
	resp, err := c.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// GetDatastore fetches the full contents of the named NMDA datastore as raw JSON.
// datastore is one of "running", "candidate", "operational", "startup", "factory-default".
func (c *Client) GetDatastore(ctx context.Context, datastore string) (json.RawMessage, error) {
	return c.GetRaw(ctx, "/ds/ietf-datastores:"+datastore)
}

// GetDatastoreTrimmed is GetDatastore without the leaves that are set to
// their default value.  Two datastores with the same effective config
// read the same this way, whichever way they were written.
func (c *Client) GetDatastoreTrimmed(ctx context.Context, datastore string) (json.RawMessage, error) {
	return c.getRawQuery(ctx, "/ds/ietf-datastores:"+datastore,
		url.Values{"with-defaults": {"trim"}})
}

// GetDatastoreExplicit is GetDatastore with what was set and nothing
// else: no default value the device filled in, but a leaf that was set
// to its default value is there.
func (c *Client) GetDatastoreExplicit(ctx context.Context, datastore string) (json.RawMessage, error) {
	return c.getRawQuery(ctx, "/ds/ietf-datastores:"+datastore,
		url.Values{"with-defaults": {"explicit"}})
}

// PutDatastore replaces the named NMDA datastore with the given raw JSON.
func (c *Client) PutDatastore(ctx context.Context, datastore string, body json.RawMessage) error {
	return c.writeJSON(ctx, http.MethodPut, "/ds/ietf-datastores:"+datastore, body)
}

// CopyDatastore copies the full contents of src into dst.  The read
// trims defaults: a candidate carries empty non-presence containers
// left by earlier edits, and written back they would stand in for a
// choice case the config no longer has.
func (c *Client) CopyDatastore(ctx context.Context, src, dst string) error {
	data, err := c.GetDatastoreTrimmed(ctx, src)
	if err != nil {
		return fmt.Errorf("copy datastore: read %s: %w", src, err)
	}
	if err := c.PutDatastore(ctx, dst, data); err != nil {
		return fmt.Errorf("copy datastore: write %s: %w", dst, err)
	}
	return nil
}

// writeJSON encodes body as JSON and sends it with the given HTTP method.
func (c *Client) writeJSON(ctx context.Context, method, path string, body any) error {
	return c.write(ctx, method, path, "application/yang-data+json", body)
}

// write encodes body as JSON and sends it with the given method and
// Content-Type.
func (c *Client) write(ctx context.Context, method, path, contentType string, body any) error {
	if err := checkPath(path); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return fmt.Errorf("encoding request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/yang-data+json")
	creds := CredentialsFromContext(ctx)
	req.SetBasicAuth(creds.Username, creds.Password)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("restconf request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK &&
		resp.StatusCode != http.StatusCreated &&
		resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// GetYANG downloads a YANG module file. YANG files are served outside the
// RESTCONF tree at /yang/{name}@{revision}.yang on the device host — mirroring
// the approach used by the Infamy test framework (yang_url = base_url + "/yang").
func (c *Client) GetYANG(ctx context.Context, name, revision string) ([]byte, error) {
	// Strip the /restconf suffix to get the host-level base URL.
	yangBase := c.baseURL
	if i := strings.LastIndex(yangBase, "/restconf"); i >= 0 {
		yangBase = yangBase[:i]
	}

	path := "/yang/" + name
	if revision != "" {
		path += "@" + revision
	}
	path += ".yang"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, yangBase+path, nil)
	if err != nil {
		return nil, err
	}
	creds := CredentialsFromContext(ctx)
	req.SetBasicAuth(creds.Username, creds.Password)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("restconf request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	return io.ReadAll(resp.Body)
}

// Upload sends a software bundle to the path a request-upload token
// names, next to the RESTCONF tree on the device.  The token is the
// permission, no credentials are sent.  Only the context bounds the call.
func (c *Client) Upload(ctx context.Context, token string, body io.Reader, size int64) error {
	base := c.baseURL
	if i := strings.LastIndex(base, "/restconf"); i >= 0 {
		base = base[:i]
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/upload/"+url.PathEscape(token), body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")

	hc := *c.httpClient
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("upload failed: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return &Error{StatusCode: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	}
	return nil
}

// GetRaw fetches a RESTCONF resource and returns the raw JSON bytes.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, error) {
	return c.getRawQuery(ctx, path, nil)
}

// getRawQuery is GetRaw with RFC 8040 query parameters, such as
// with-defaults, which the path itself must not carry.
func (c *Client) getRawQuery(ctx context.Context, path string, query url.Values) ([]byte, error) {
	resp, err := c.doRequest(ctx, http.MethodGet, path, query)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	return io.ReadAll(resp.Body)
}

// CheckAuth verifies that the given credentials are accepted by rousette.
// It does a simple GET against /data/ietf-system:system with Basic Auth.
func (c *Client) CheckAuth(username, password string) error {
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		c.baseURL+"/data/ietf-system:system",
		nil,
	)
	if err != nil {
		return err
	}

	req.Header.Set("Accept", "application/yang-data+json")
	req.SetBasicAuth(username, password)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("restconf request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return &AuthError{Code: resp.StatusCode}
	}
	if resp.StatusCode != http.StatusOK {
		return parseError(resp)
	}

	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "yang-data+json") {
		return fmt.Errorf("unexpected content-type from RESTCONF server: %q", ct)
	}

	return nil
}

// escapeZoneID replaces bare "%" in IPv6 zone IDs with "%25" so that
// Go's url.Parse doesn't reject them as invalid percent-encoding.
// e.g. "https://[ff02::1%qtap1]/restconf" → "https://[ff02::1%25qtap1]/restconf"
func escapeZoneID(rawURL string) string {
	open := strings.Index(rawURL, "[")
	close := strings.Index(rawURL, "]")
	if open < 0 || close < 0 || close < open {
		return rawURL
	}

	host := rawURL[open:close]
	if pct := strings.Index(host, "%"); pct >= 0 && !strings.HasPrefix(host[pct:], "%25") {
		return rawURL[:open+pct] + "%25" + rawURL[open+pct+1:]
	}
	return rawURL
}

// keyEscaper encodes the reserved characters url.PathEscape leaves alone.
var keyEscaper = strings.NewReplacer("$", "%24", "&", "%26", "+", "%2B", ":", "%3A", "=", "%3D", "@", "%40")

// EscapeKey percent-encodes a RESTCONF list-key value for use in a URL path.
// rousette refuses every RFC 3986 reserved character in a key value.
func EscapeKey(s string) string {
	return keyEscaper.Replace(url.PathEscape(s))
}
