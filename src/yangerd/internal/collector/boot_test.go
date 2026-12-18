package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/kernelkit/infix/src/yangerd/internal/testutil"
)

const (
	testOSRelease = `NAME="Infix"
VERSION_ID="25.01.0"
BUILD_ID="v25.01.0"
ARCHITECTURE="x86_64"
HOME_URL="https://kernelkit.github.io"
`

	testRaucStatus = `{
  "compatible": "Infix x86_64",
  "variant": "",
  "booted": "rootfs.0",
  "slots": [
    {
      "rootfs.0": {
        "bootname": "A",
        "class": "rootfs",
        "state": "booted",
        "slot_status": {
          "bundle": {
            "compatible": "Infix x86_64",
            "version": "25.01.0"
          },
          "checksum": {
            "sha256": "abc123",
            "size": 134217728
          },
          "installed": {
            "timestamp": "2025-01-15T10:30:00Z",
            "count": 3
          },
          "activated": {
            "timestamp": "2025-01-15T10:31:00Z",
            "count": 3
          }
        }
      }
    },
    {
      "rootfs.1": {
        "bootname": "B",
        "class": "rootfs",
        "state": "inactive",
        "slot_status": {
          "bundle": {
            "compatible": "Infix x86_64",
            "version": "24.10.0"
          },
          "checksum": {
            "sha256": "def456",
            "size": 130000000
          },
          "installed": {
            "timestamp": "2024-10-01T08:00:00Z",
            "count": 1
          },
          "activated": {
            "timestamp": "2024-10-01T08:01:00Z",
            "count": 1
          }
        }
      }
    }
  ]
}`

	testBootOrder = "BOOT_ORDER=A B\n"
)

func TestBootPlatform(t *testing.T) {
	fs := &testutil.MockFileReader{
		Files: map[string][]byte{
			"/etc/os-release": []byte(testOSRelease),
		},
	}

	raw := BootPlatform(fs)
	if raw == nil {
		t.Fatal("BootPlatform returned nil")
	}

	var result map[string]interface{}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	platform, ok := result["platform"].(map[string]interface{})
	if !ok {
		t.Fatal("missing platform key")
	}

	checks := map[string]string{
		"os-name":    "Infix",
		"os-version": "25.01.0",
		"os-release": "v25.01.0",
		"machine":    "x86_64",
	}
	for key, expected := range checks {
		got, ok := platform[key].(string)
		if !ok || got != expected {
			t.Fatalf("platform[%q]: expected %q, got %v", key, expected, platform[key])
		}
	}
}

func TestBootPlatformMissingFile(t *testing.T) {
	fs := &testutil.MockFileReader{Files: map[string][]byte{}}
	raw := BootPlatform(fs)
	if raw != nil {
		t.Fatalf("expected nil for missing os-release, got %s", raw)
	}
}

func TestBootSoftware(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{
			"rauc status --detailed --output-format=json": []byte(testRaucStatus),
			"fw_printenv BOOT_ORDER":                      []byte(testBootOrder),
		},
		Errors: map[string]error{},
	}

	raw := BootSoftware(context.Background(), runner)
	if raw == nil {
		t.Fatal("BootSoftware returned nil")
	}

	var result map[string]interface{}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	sw, ok := result["infix-system:software"].(map[string]interface{})
	if !ok {
		t.Fatal("missing infix-system:software key")
	}

	if sw["compatible"] != "Infix x86_64" {
		t.Fatalf("compatible: expected 'Infix x86_64', got %v", sw["compatible"])
	}
	if sw["booted"] != "rootfs.0" {
		t.Fatalf("booted: expected 'rootfs.0', got %v", sw["booted"])
	}

	bootOrder, ok := sw["boot-order"].([]interface{})
	if !ok || len(bootOrder) != 2 {
		t.Fatalf("expected boot-order [A B], got %v", sw["boot-order"])
	}
	if bootOrder[0] != "A" || bootOrder[1] != "B" {
		t.Fatalf("boot-order: expected [A B], got %v", bootOrder)
	}

	slots, ok := sw["slot"].([]interface{})
	if !ok || len(slots) != 2 {
		t.Fatalf("expected 2 slots, got %v", sw["slot"])
	}
}

func TestBootSoftwareAllCommandsFail(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{},
		Errors: map[string]error{
			"rauc status --detailed --output-format=json": fmt.Errorf("not found"),
			"fw_printenv BOOT_ORDER":                      fmt.Errorf("not found"),
			"/usr/libexec/confd/bareboxcfg --get-order":   fmt.Errorf("not found"),
		},
	}

	raw := BootSoftware(context.Background(), runner)
	if raw == nil {
		t.Fatal("BootSoftware should return non-nil even when all commands fail")
	}

	var result map[string]interface{}
	json.Unmarshal(raw, &result)
	sw := result["infix-system:software"].(map[string]interface{})
	if _, ok := sw["boot-order"]; ok {
		t.Fatal("boot-order should not be present when commands fail")
	}
}

func TestReadBootOrderFwPrintenv(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{
			"fw_printenv BOOT_ORDER": []byte("BOOT_ORDER=A B\n"),
		},
		Errors: map[string]error{},
	}

	order := ReadBootOrder(context.Background(), runner)
	if len(order) != 2 || order[0] != "A" || order[1] != "B" {
		t.Fatalf("expected [A B], got %v", order)
	}
}

func TestReadBootOrderBareboxFallback(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{
			"/usr/libexec/confd/bareboxcfg --get-order": []byte("B A\n"),
		},
		Errors: map[string]error{
			"fw_printenv BOOT_ORDER": fmt.Errorf("command not found"),
		},
	}

	order := ReadBootOrder(context.Background(), runner)
	if len(order) != 2 || order[0] != "B" || order[1] != "A" {
		t.Fatalf("expected [B A], got %v", order)
	}
}

func TestReadBootOrderBothFail(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{},
		Errors: map[string]error{
			"fw_printenv BOOT_ORDER":                    fmt.Errorf("not found"),
			"/usr/libexec/confd/bareboxcfg --get-order": fmt.Errorf("not found"),
		},
	}

	order := ReadBootOrder(context.Background(), runner)
	if order != nil {
		t.Fatalf("expected nil, got %v", order)
	}
}

func TestBootSoftwareBareboxBootname(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{
			"rauc status --detailed --output-format=json": []byte(`{
  "booted": "internal-primary",
  "slots": [{"rootfs.0": {"bootname": "internal-primary", "class": "rootfs", "state": "booted"}}]
}`),
			"/usr/libexec/confd/bareboxcfg --get-order": []byte("primary secondary\n"),
		},
		Errors: map[string]error{
			"fw_printenv BOOT_ORDER": fmt.Errorf("not found"),
		},
	}

	var result map[string]map[string]interface{}
	json.Unmarshal(BootSoftware(context.Background(), runner), &result)
	sw := result["infix-system:software"]

	if sw["booted"] != "primary" {
		t.Fatalf("booted: expected 'primary', got %v", sw["booted"])
	}
	slot := sw["slot"].([]interface{})[0].(map[string]interface{})
	if slot["bootname"] != "primary" {
		t.Fatalf("bootname: expected 'primary', got %v", slot["bootname"])
	}
}

func TestBareboxStateDevice(t *testing.T) {
	fs := &testutil.MockFileReader{
		Files: map[string][]byte{
			"/etc/partition-uuid": []byte("AUX_UUID=\"78460f84-de84-4fe7-89bd-4c1f433b2230\"\n" +
				"BAREBOX_STATE_UUID=\"80ca5554-c020-11f1-ba4d-b3c49d5dbf47\"\n"),
		},
	}

	dev := BareboxStateDevice(fs)
	if dev != "/dev/disk/by-partuuid/80ca5554-c020-11f1-ba4d-b3c49d5dbf47" {
		t.Fatalf("unexpected device %q", dev)
	}
}

func TestBareboxStateDeviceMissing(t *testing.T) {
	fs := &testutil.MockFileReader{Files: map[string][]byte{}}

	if dev := BareboxStateDevice(fs); dev != "" {
		t.Fatalf("expected empty, got %q", dev)
	}
}

func TestBootSoftwareSlotWithoutBootname(t *testing.T) {
	runner := &testutil.MockRunner{
		Results: map[string][]byte{
			"rauc status --detailed --output-format=json": []byte(`{
  "booted": "internal-primary",
  "slots": [{"esp.0": {"bootname": null, "class": "esp", "state": "inactive"}}]
}`),
		},
		Errors: map[string]error{
			"fw_printenv BOOT_ORDER":                    fmt.Errorf("not found"),
			"/usr/libexec/confd/bareboxcfg --get-order": fmt.Errorf("not found"),
		},
	}

	var result map[string]map[string]interface{}
	json.Unmarshal(BootSoftware(context.Background(), runner), &result)
	sw := result["infix-system:software"]

	slot := sw["slot"].([]interface{})[0].(map[string]interface{})
	if bootname, ok := slot["bootname"]; ok {
		t.Fatalf("bootname: expected none, got %v", bootname)
	}
}
