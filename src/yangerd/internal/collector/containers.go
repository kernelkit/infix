package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StateGlob matches the state file ixcont keeps per container.
const StateGlob = "/run/containers/*/state.json"

const cgroupRoot = "/sys/fs/cgroup"

// collectTimeout bounds one full collection: an ip stuck on a network
// namespace on its way out must not wedge the container monitor.
const collectTimeout = 60 * time.Second

// containerState is what ixcont writes to state.json.  Networks is nil
// for a container sharing the host's network namespace.
type containerState struct {
	Name     string              `json:"name"`
	ID       string              `json:"id"`
	Image    string              `json:"image"`
	ImageID  string              `json:"image-id"`
	Cmdline  string              `json:"cmdline"`
	Status   string              `json:"status"`
	Started  float64             `json:"started"`
	Networks *[]containerNetwork `json:"networks"`
	Cgroup   string              `json:"cgroup"`
}

type containerNetwork struct {
	Name      string   `json:"name"`
	Ifname    string   `json:"ifname"`
	Addresses []string `json:"addresses"`
}

// cpuSample remembers the last cgroup CPU reading per container, so
// the next read can report a percentage over the interval.
type cpuSample struct {
	usec uint64
	at   time.Time
}

// netSample is the traffic of a container's interfaces, as of the last
// container or network event.  Reading it takes a fork per container,
// which a read of the table may not cost.
type netSample struct {
	rx, tx uint64
}

var (
	sampleMu sync.Mutex
	cpuPrev  = map[string]cpuSample{}
	netLast  = map[string]netSample{}
)

// containerCollector gathers infix-containers operational data from
// what ixcont wrote and what the cgroup of each container says.
type containerCollector struct {
	fs FileReader
}

// loadStates reads every container state file, in name order.
func loadStates(fs FileReader) []containerState {
	paths, err := fs.Glob(StateGlob)
	if err != nil {
		return nil
	}
	var states []containerState
	for _, path := range paths {
		data, err := fs.ReadFile(path)
		if err != nil {
			continue
		}
		var st containerState
		if err := json.Unmarshal(data, &st); err != nil || st.Name == "" {
			log.Printf("collector containers: %s: %v", path, err)
			continue
		}
		states = append(states, st)
	}
	return states
}

// ContainerNetworks maps each container network to the containers using
// it, all of them, so a stopped container still shows up in the list of
// a network it shares.
func ContainerNetworks(fs FileReader) map[string][]string {
	networks := map[string][]string{}
	for _, st := range loadStates(fs) {
		if st.Networks == nil {
			continue
		}
		for _, n := range *st.Networks {
			networks[n.Name] = append(networks[n.Name], st.Name)
		}
	}
	return networks
}

// CollectContainers runs a full container collection and returns the
// result as JSON suitable for tree.Set("infix-containers:containers"),
// or nil when no container exists, so an enabled but idle container
// feature does not surface as operational data.  It is for the events
// that change the set of containers, and the only place that forks.
func CollectContainers(cmd CommandRunner, fs FileReader) json.RawMessage {
	ctx, cancel := context.WithTimeout(context.Background(), collectTimeout)
	defer cancel()

	states := loadStates(fs)
	sampleNetIO(ctx, cmd, states)
	return containerTable(fs, states)
}

// LiveContainers is the on-demand view of the same table.  Whether a
// container runs, for how long and what it uses changes without any
// event, so it is read when asked for: the state files and the cgroup
// of each container, a handful of small files.
func LiveContainers(fs FileReader) json.RawMessage {
	return containerTable(fs, loadStates(fs))
}

func containerTable(fs FileReader, states []containerState) json.RawMessage {
	c := &containerCollector{fs: fs}
	containers := []interface{}{}
	for _, st := range states {
		containers = append(containers, c.container(st))
	}
	if len(containers) == 0 {
		return nil
	}

	data, err := json.Marshal(map[string]interface{}{"container": containers})
	if err != nil {
		return nil
	}
	return data
}

// running is true while the cgroup of the container holds a process.
// crun removes the cgroup when the container is gone.
func (c *containerCollector) running(st containerState) bool {
	if st.Cgroup == "" {
		return false
	}
	for _, line := range strings.Split(c.cgroupFile(st, "cgroup.events"), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "populated" {
			return fields[1] == "1"
		}
	}
	return false
}

func (c *containerCollector) cgroupFile(st containerState, name string) string {
	data, err := c.fs.ReadFile(filepath.Join(cgroupRoot, st.Cgroup, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (c *containerCollector) limits(st containerState) map[string]interface{} {
	memVal := parseCgroupMemory(c.cgroupFile(st, "memory.max"))
	cpuVal := parseCgroupCPU(c.cgroupFile(st, "cpu.max"))
	if memVal <= 0 && cpuVal <= 0 {
		return nil
	}
	result := make(map[string]interface{})
	if memVal > 0 {
		result["memory"] = strconv.Itoa(memVal)
	}
	if cpuVal > 0 {
		result["cpu"] = cpuVal
	}
	return result
}

// cpuStatUsage returns usage_usec from a cgroup v2 cpu.stat.
func cpuStatUsage(stat string) uint64 {
	for _, line := range strings.Split(stat, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "usage_usec" {
			v, _ := strconv.ParseUint(fields[1], 10, 64)
			return v
		}
	}
	return 0
}

// ioStatBytes sums rbytes and wbytes over all devices in io.stat.
func ioStatBytes(stat string) (uint64, uint64) {
	var rd, wr uint64
	for _, line := range strings.Split(stat, "\n") {
		for _, field := range strings.Fields(line) {
			key, val, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			v, _ := strconv.ParseUint(val, 10, 64)
			switch key {
			case "rbytes":
				rd += v
			case "wbytes":
				wr += v
			}
		}
	}
	return rd, wr
}

// sampleNetIO reads the traffic of every container with a network
// namespace of its own, and forgets that of the ones that are gone.
func sampleNetIO(ctx context.Context, cmd CommandRunner, states []containerState) {
	samples := map[string]netSample{}
	for _, st := range states {
		if rx, tx, ok := netIO(ctx, cmd, st); ok {
			samples[st.Name] = netSample{rx: rx, tx: tx}
		}
	}
	sampleMu.Lock()
	netLast = samples
	sampleMu.Unlock()
}

func netIO(ctx context.Context, cmd CommandRunner, st containerState) (uint64, uint64, bool) {
	if st.Networks == nil {
		return 0, 0, false
	}
	var links []struct {
		Ifname string `json:"ifname"`
		Stats  struct {
			RX struct {
				Bytes uint64 `json:"bytes"`
			} `json:"rx"`
			TX struct {
				Bytes uint64 `json:"bytes"`
			} `json:"tx"`
		} `json:"stats64"`
	}
	if err := runJSON(ctx, cmd, &links, "ip", "-n", st.Name, "-s", "-j", "link", "show"); err != nil {
		return 0, 0, false
	}
	var rx, tx uint64
	for _, l := range links {
		if l.Ifname == "lo" {
			continue
		}
		rx += l.Stats.RX.Bytes
		tx += l.Stats.TX.Bytes
	}
	return rx, tx, true
}

func (c *containerCollector) usage(st containerState) map[string]interface{} {
	rusage := make(map[string]interface{})

	if mem, err := strconv.ParseUint(c.cgroupFile(st, "memory.current"), 10, 64); err == nil {
		rusage["memory"] = strconv.FormatUint(mem/1024, 10)
	}

	now := time.Now()
	usec := cpuStatUsage(c.cgroupFile(st, "cpu.stat"))
	sampleMu.Lock()
	prev, ok := cpuPrev[st.Name]
	cpuPrev[st.Name] = cpuSample{usec: usec, at: now}
	net, sampled := netLast[st.Name]
	sampleMu.Unlock()
	if ok && usec >= prev.usec && now.After(prev.at) {
		pct := float64(usec-prev.usec) / float64(now.Sub(prev.at).Microseconds()) * 100
		rusage["cpu"] = fmt.Sprintf("%.2f", pct)
	} else {
		rusage["cpu"] = "0.00"
	}

	if rd, wr := ioStatBytes(c.cgroupFile(st, "io.stat")); rd > 0 || wr > 0 {
		bio := make(map[string]interface{})
		if rd > 0 {
			bio["read"] = strconv.FormatUint(rd/1024, 10)
		}
		if wr > 0 {
			bio["write"] = strconv.FormatUint(wr/1024, 10)
		}
		rusage["block-io"] = bio
	}

	if sampled && (net.rx > 0 || net.tx > 0) {
		nio := make(map[string]interface{})
		if net.rx > 0 {
			nio["received"] = strconv.FormatUint(net.rx/1024, 10)
		}
		if net.tx > 0 {
			nio["sent"] = strconv.FormatUint(net.tx/1024, 10)
		}
		rusage["net-io"] = nio
	}

	if pids, err := strconv.Atoi(c.cgroupFile(st, "pids.current")); err == nil {
		rusage["pids"] = pids
	}

	return rusage
}

func (c *containerCollector) network(st containerState) map[string]interface{} {
	if st.Networks == nil {
		return map[string]interface{}{"host": true}
	}

	ifaces := []interface{}{}
	for _, n := range *st.Networks {
		ifaces = append(ifaces, map[string]interface{}{"name": n.Name})
	}
	return map[string]interface{}{"interface": ifaces}
}

// status says in a few words what the container is up to.  ixcont
// records when it starts and stops one, not when it exits by itself,
// so a container recorded as running without a process has exited.
func status(st containerState, running bool) string {
	switch {
	case running:
		return "Up " + time.Since(time.Unix(int64(st.Started), 0)).Round(time.Second).String()
	case st.Status == "running":
		return "exited"
	}
	return st.Status
}

func (c *containerCollector) container(st containerState) map[string]interface{} {
	running := c.running(st)
	status := status(st, running)

	out := map[string]interface{}{
		"name":    st.Name,
		"running": running,
		"status":  status,
		"network": c.network(st),
	}
	// A failed setup leaves only name and status behind; an empty
	// string fails the YANG patterns and would drop the whole entry.
	for key, val := range map[string]string{"id": st.ID, "image": st.Image, "image-id": st.ImageID, "cmdline": st.Cmdline} {
		if val != "" {
			out[key] = val
		}
	}
	if limits := c.limits(st); limits != nil {
		out["resource-limit"] = limits
	}
	if running {
		out["resource-usage"] = c.usage(st)
	}

	return out
}

func parseCgroupMemory(memStr string) int {
	memStr = strings.TrimSpace(memStr)
	if memStr == "" || memStr == "max" {
		return 0
	}

	memBytes, err := strconv.ParseUint(memStr, 10, 64)
	if err != nil {
		return 0
	}

	return int(memBytes / 1024)
}

func parseCgroupCPU(cpuStr string) int {
	cpuStr = strings.TrimSpace(cpuStr)
	if cpuStr == "" {
		return 0
	}

	parts := strings.Fields(cpuStr)
	if len(parts) != 2 || parts[0] == "max" {
		return 0
	}

	quota, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0
	}
	period, err := strconv.Atoi(parts[1])
	if err != nil || period == 0 {
		return 0
	}

	return (quota * 1000) / period
}
