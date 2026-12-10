package dhcpmonitor

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// now is 1000 seconds after boot.
var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func newMonitor(t *testing.T) *Monitor {
	t.Helper()
	m := New(nil)
	m.dir = t.TempDir()
	m.uptime = func() time.Duration { return 1000 * time.Second }
	return m
}

func write(t *testing.T, m *Monitor, name, data string) {
	t.Helper()
	tmp := filepath.Join(m.dir, name+"+")
	if err := os.WriteFile(tmp, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(m.dir, name)); err != nil {
		t.Fatal(err)
	}
}

func TestIPv4(t *testing.T) {
	m := newMonitor(t)
	write(t, m, "e1-ipv4.json", `{"state":"bound","server":"192.168.1.1","lease-time":"3600","acquired":"400","renewed":"",
		"router":"192.168.1.1","dns":"192.168.1.1 192.168.1.2 192.168.1.1","search":"example.com lab.example.com.",
		"ntp":"192.168.1.3","hostname":"client1"}`)
	write(t, m, "br-lan-ipv4.json", `{"state":"bound","server":"10.0.0.1","lease-time":"600","acquired":"100","renewed":"700"}`)
	write(t, m, "e2-ipv4.json", `{"state":"no-lease"}`)
	m.scan()

	got := m.Leases(now)
	want := map[string]map[string]any{
		"e1": {"ipv4": map[string]any{
			"state":      "bound",
			"server":     "192.168.1.1",
			"lease-time": uint64(3600),
			"acquired":   "2026-12-10T11:50:00+00:00",
			"expires":    "2026-12-10T12:50:00+00:00",
			"router":     []string{"192.168.1.1"},
			"dns-server": []string{"192.168.1.1", "192.168.1.2"},
			"search":     []string{"example.com", "lab.example.com"},
			"ntp-server": []string{"192.168.1.3"},
			"hostname":   "client1",
		}},
		"br-lan": {"ipv4": map[string]any{
			"state":      "bound",
			"server":     "10.0.0.1",
			"lease-time": uint64(600),
			"acquired":   "2026-12-10T11:45:00+00:00",
			"renewed":    "2026-12-10T11:55:00+00:00",
			"expires":    "2026-12-10T12:05:00+00:00",
		}},
		"e2": {"ipv4": map[string]any{"state": "no-lease"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestIPv6(t *testing.T) {
	m := newMonitor(t)
	write(t, m, "e1-ipv6.json", `{"state":"bound","server":"fe80::1","updated":"940",
		"prefixes":[{"prefix":"2001:db8:100::/56","preferred":"1800","valid":"3600"},
		            {"prefix":"2001:db8:200::/56","preferred":"4294967295","valid":"4294967295"}]}`)
	write(t, m, "e2-ipv6.json", `{"state":"informed","server":"fe80::2","updated":"1000","prefixes":[],
		"dns":"2001:db8::53","search":"example.com","ntp":" 2001:db8::123"}`)
	m.scan()

	got := m.Leases(now)
	want := map[string]map[string]any{
		"e1": {"ipv6": map[string]any{
			"state":   "bound",
			"server":  "fe80::1",
			"updated": "2026-12-10T11:59:00+00:00",
			"delegated-prefix": []map[string]any{
				{
					"prefix":          "2001:db8:100::/56",
					"preferred-until": "2026-12-10T12:29:00+00:00",
					"valid-until":     "2026-12-10T12:59:00+00:00",
				},
				{"prefix": "2001:db8:200::/56"},
			},
		}},
		"e2": {"ipv6": map[string]any{
			"state":      "informed",
			"server":     "fe80::2",
			"updated":    "2026-12-10T12:00:00+00:00",
			"dns-server": []string{"2001:db8::53"},
			"search":     []string{"example.com"},
			"ntp-server": []string{"2001:db8::123"},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestBadValues(t *testing.T) {
	m := newMonitor(t)
	write(t, m, "e1-ipv4.json", `{"state":"bound","server":"fe80::1","lease-time":"soon","acquired":"-1",
		"router":"gateway","dns":"2001:db8::53","search":"-bad-.example.com a..b"}`)
	write(t, m, "e2-ipv4.json", `{"state":"confused"}`)
	write(t, m, "e3-ipv4.json", `not json`)
	write(t, m, "e4.json", `{"state":"bound"}`)
	m.scan()

	got := m.Leases(now)
	want := map[string]map[string]any{
		"e1": {"ipv4": map[string]any{"state": "bound"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestRun(t *testing.T) {
	m := newMonitor(t)
	updates := make(chan struct{}, 16)
	m.SetOnUpdate(func() { updates <- struct{}{} })

	write(t, m, "e1-ipv4.json", `{"state":"no-lease"}`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	state := func(ifname string) any {
		lease, _ := m.Leases(now)[ifname]["ipv4"].(map[string]any)
		return lease["state"]
	}
	wait := func(ifname string, want any) {
		t.Helper()
		for {
			if state(ifname) == want {
				return
			}
			select {
			case <-updates:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: state %v, want %v", ifname, state(ifname), want)
			}
		}
	}

	wait("e1", "no-lease")

	write(t, m, "e1-ipv4.json", `{"state":"bound","lease-time":"60","acquired":"990"}`)
	wait("e1", "bound")

	write(t, m, "e2-ipv4.json", `{"state":"no-lease"}`)
	wait("e2", "no-lease")

	if err := os.Remove(filepath.Join(m.dir, "e1-ipv4.json")); err != nil {
		t.Fatal(err)
	}
	wait("e1", nil)
	wait("e2", "no-lease")
}
