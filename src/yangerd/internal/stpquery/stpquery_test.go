package stpquery

import (
	"testing"
	"time"
)

// The topology-change time only moves when the change count does.
func TestTCTimeStableUntilCountChanges(t *testing.T) {
	first := tcTime("br-test", 3, 10)
	time.Sleep(1100 * time.Millisecond)
	if again := tcTime("br-test", 3, 11); !again.Equal(first) {
		t.Fatalf("time moved without a new change: %v -> %v", first, again)
	}
	if next := tcTime("br-test", 4, 0); !next.After(first) {
		t.Fatalf("new change kept the old time: %v", next)
	}
}

func TestRootValues(t *testing.T) {
	root := BridgeID{0x10, 0x00, 0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	stp := buildBridgeSTP("br0", &CISTBridgeStatus{
		DesignatedRoot:   root,
		RootPathCost:     20000,
		RootMaxAge:       18,
		RootForwardDelay: 10,
	})

	cist := stp["cist"].(map[string]any)
	if cist["root-path-cost"] != uint32(20000) {
		t.Errorf("root-path-cost = %v", cist["root-path-cost"])
	}
	times := stp["root-times"].(map[string]any)
	if times["forward-delay"] != 10 || times["max-age"] != 18 {
		t.Errorf("root-times = %v", times)
	}

	port := buildPortSTP(&CISTPortStatus{DesignatedRoot: root, DesignatedExternalCost: 20000})
	des := port["cist"].(map[string]any)["designated"].(map[string]any)
	id := des["root-id"].(map[string]any)
	if id["priority"] != 1 || id["address"] != "02:00:00:00:00:01" {
		t.Errorf("designated root-id = %v", id)
	}
	if des["root-path-cost"] != uint32(20000) {
		t.Errorf("designated root-path-cost = %v", des["root-path-cost"])
	}
}
