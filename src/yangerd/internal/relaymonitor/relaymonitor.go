// Package relaymonitor keeps the operational state of the DHCP relay
// agent, infix-dhcp-relay:dhcp-relay, in sync with dhcprelayd.  The
// daemon replaces its status file with rename() when something changed,
// at most once a second, and removes it when it exits, so the file is
// watched with inotify and never polled.
package relaymonitor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kernelkit/infix/src/yangerd/internal/inotify"
	"github.com/kernelkit/infix/src/yangerd/internal/tree"
)

const (
	treeKey    = "infix-dhcp-relay:dhcp-relay"
	statusPath = "/run/dhcprelayd/status.json"
)

// counter is a counter32.  The relay agent counts further, a counter32
// wraps.
type counter uint32

func (c *counter) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseUint(string(b), 10, 64)
	if err != nil {
		return err
	}
	*c = counter(v)
	return nil
}

// server is a DHCP server in the status file.
type server struct {
	Address   string  `json:"address"`
	Requests  counter `json:"requests"`
	Replies   counter `json:"replies"`
	LastReply string  `json:"last-reply"`
}

// client is the client a request was last relayed for.
type client struct {
	MAC     string `json:"mac"`
	Time    string `json:"time"`
	Address string `json:"address"`
	Server  string `json:"server"`
}

// port is what requests are relayed from: a bridge port, or the
// interface itself when it is not a bridge.
type port struct {
	Name     string  `json:"name"`
	Requests counter `json:"requests"`
	Relayed  counter `json:"relayed"`
	Dropped  counter `json:"dropped"`
	Replies  counter `json:"replies"`
	Client   *client `json:"client"`
}

type iface struct {
	Name    string   `json:"name"`
	Gateway string   `json:"gateway-address"`
	Servers []server `json:"servers"`
	Ports   []port   `json:"ports"`
}

type status struct {
	Servers    []server `json:"servers"`
	Interfaces []iface  `json:"interfaces"`
}

// Monitor watches the status file of dhcprelayd.
type Monitor struct {
	tree *tree.Tree
	log  *slog.Logger

	// path is the status file; overridable in tests.
	path string
}

// New creates a Monitor.
func New(t *tree.Tree, log *slog.Logger) *Monitor {
	if log == nil {
		log = slog.Default()
	}
	return &Monitor{tree: t, log: log, path: statusPath}
}

// Run follows the status file until ctx is cancelled.
func (m *Monitor) Run(ctx context.Context) error {
	w, err := inotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("inotify: %w", err)
	}
	defer w.Close()

	// The daemon creates the directory when it starts, which may be
	// after us, or never.
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if err := w.Add(dir); err != nil {
		return fmt.Errorf("watch %s: %w", dir, err)
	}

	m.update()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case ev, ok := <-w.Events:
			if !ok {
				return fmt.Errorf("watcher closed")
			}
			// The temporary file it is written to is not of interest
			if ev.Name == m.path {
				m.update()
			}

		case err, ok := <-w.Errors:
			if !ok {
				return fmt.Errorf("watcher error channel closed")
			}
			m.log.Warn("relay monitor: inotify error", "err", err)
			m.update()
		}
	}
}

// update reads the status file and replaces the subtree, or removes it
// when the relay agent is not running.
func (m *Monitor) update() {
	data, err := os.ReadFile(m.path)
	if err != nil {
		m.tree.Delete(treeKey)
		return
	}

	var st status
	if err := json.Unmarshal(data, &st); err != nil {
		m.log.Warn("relay monitor: status file", "err", err)
		return
	}

	out, err := json.Marshal(transform(st))
	if err != nil {
		m.log.Warn("relay monitor: marshal", "err", err)
		return
	}
	m.tree.Set(treeKey, out)
}

// transform maps the status file to the dhcp-relay container.
func transform(st status) map[string]any {
	relay := map[string]any{}

	if list := servers(st.Servers); list != nil {
		relay["server"] = list
	}

	var ifaces []map[string]any
	for _, ifc := range st.Interfaces {
		entry := map[string]any{"name": ifc.Name}
		if ifc.Gateway != "" {
			entry["gateway-address"] = ifc.Gateway
		}
		if list := servers(ifc.Servers); list != nil {
			entry["server"] = list
		}

		// A bridge has its ports, anything else is its own only port
		var sum port
		var ports []map[string]any
		for _, p := range ifc.Ports {
			sum.Requests += p.Requests
			sum.Relayed += p.Relayed
			sum.Dropped += p.Dropped
			sum.Replies += p.Replies

			if p.Name == ifc.Name {
				if c := clientNode(p.Client); c != nil {
					entry["client"] = c
				}
				continue
			}

			pe := map[string]any{"name": p.Name, "statistics": statistics(p)}
			if c := clientNode(p.Client); c != nil {
				pe["client"] = c
			}
			ports = append(ports, pe)
		}
		entry["statistics"] = statistics(sum)
		if ports != nil {
			entry["port"] = ports
		}
		ifaces = append(ifaces, entry)
	}
	if ifaces != nil {
		relay["interface"] = ifaces
	}

	return relay
}

func statistics(p port) map[string]any {
	return map[string]any{
		"requests-received": p.Requests,
		"requests-relayed":  p.Relayed,
		"requests-dropped":  p.Dropped,
		"replies-relayed":   p.Replies,
	}
}

func clientNode(c *client) map[string]any {
	if c == nil {
		return nil
	}

	node := map[string]any{
		"phys-address": strings.ToLower(c.MAC),
		"last-request": c.Time,
	}
	if c.Address != "" {
		node["address"] = c.Address
		node["server"] = c.Server
	}
	return node
}

func servers(list []server) []map[string]any {
	var out []map[string]any

	for _, s := range list {
		stats := map[string]any{
			"requests-sent":    s.Requests,
			"replies-received": s.Replies,
		}
		if s.LastReply != "" {
			stats["last-reply"] = s.LastReply
		}
		out = append(out, map[string]any{"address": s.Address, "statistics": stats})
	}
	return out
}
