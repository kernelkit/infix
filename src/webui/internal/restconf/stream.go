// SPDX-License-Identifier: MIT

package restconf

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Subscribe establishes a subscription to the NETCONF event stream and
// opens it.  A filter, an XPath with module names as prefixes, limits it
// to the notifications that match, empty means all.  The channel delivers each notification as a JSON object
// keyed by "module:name", without its envelope, and is closed when the
// stream ends or ctx is cancelled.  Notifications sent before Subscribe
// returns are not seen, so subscribe first and then start what is to be
// followed.
func (c *Client) Subscribe(ctx context.Context, filter string) (<-chan map[string]json.RawMessage, error) {
	params := map[string]any{
		"stream":   "NETCONF",
		"encoding": "encode-json",
	}
	if filter != "" {
		params["stream-xpath-filter"] = filter
	}
	input := map[string]any{"ietf-subscribed-notifications:input": params}
	var reply struct {
		Output struct {
			URI string `json:"ietf-restconf-subscribed-notifications:uri"`
		} `json:"ietf-subscribed-notifications:output"`
	}
	if err := c.CallRPC(ctx, "/operations/ietf-subscribed-notifications:establish-subscription", input, &reply); err != nil {
		return nil, err
	}

	// The reply names the server as the client is expected to see it,
	// only the path is ours to use
	uri, err := url.Parse(reply.Output.URI)
	if err != nil || !strings.HasPrefix(uri.Path, "/streams/") || checkPath(uri.Path) != nil {
		return nil, fmt.Errorf("restconf: invalid stream uri %q", reply.Output.URI)
	}
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, err
	}
	base.Path, base.RawPath = uri.Path, ""

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	creds := CredentialsFromContext(ctx)
	req.SetBasicAuth(creds.Username, creds.Password)

	hc := *c.httpClient
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("restconf request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, parseError(resp)
	}

	events := make(chan map[string]json.RawMessage, 16)
	go func() {
		defer close(events)
		defer resp.Body.Close()

		var data []string
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				data = append(data, strings.TrimPrefix(line, "data:"))
				continue
			}
			if line != "" || len(data) == 0 {
				continue
			}

			var event struct {
				Notification map[string]json.RawMessage `json:"ietf-restconf:notification"`
			}
			err := json.Unmarshal([]byte(strings.Join(data, "\n")), &event)
			data = nil
			if err != nil {
				continue
			}
			delete(event.Notification, "eventTime")

			select {
			case events <- event.Notification:
			case <-ctx.Done():
				return
			}
		}
	}()

	return events, nil
}
