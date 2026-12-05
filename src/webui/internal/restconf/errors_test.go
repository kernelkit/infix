package restconf

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestParseErrorUnwrapsSysrepoFraming(t *testing.T) {
	body := `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"operation-failed",` +
		`"error-message":"Internal server error due to sysrepo exception: Couldn't send RPC: ` +
		`SR_ERR_OPERATION_FAILED Support data collection failed: /mnt/cfg has 9 MB free, collection needs about 37 MB ` +
		`(SR_ERR_OPERATION_FAILED) NETCONF: application: operation-failed: ` +
		`Support data collection failed: /mnt/cfg has 9 MB free, collection needs about 37 MB"}]}}`
	resp := &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader(body))}

	err := parseError(resp)

	re, ok := err.(*Error)
	if !ok {
		t.Fatalf("not a *Error: %T", err)
	}
	want := "Support data collection failed: /mnt/cfg has 9 MB free, collection needs about 37 MB"
	if re.Message != want {
		t.Errorf("message %q, want %q", re.Message, want)
	}
}

func TestParseErrorKeepsPlainMessage(t *testing.T) {
	body := `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"access-denied",` +
		`"error-message":"Access denied."}]}}`
	resp := &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(body))}

	re := parseError(resp).(*Error)
	if re.Message != "Access denied." {
		t.Errorf("message %q", re.Message)
	}
}

func TestParseErrorNamesTheNode(t *testing.T) {
	body := `{"ietf-restconf:errors":{"error":[{"error-type":"protocol","error-tag":"invalid-value",` +
		`"error-message":"Validation failure: Unsatisfied pattern - \"bad host!\" does not match \"[a-z]+\".",` +
		`"error-path":"/ietf-system:system/hostname"}]}}`
	resp := &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(body))}

	re := parseError(resp).(*Error)
	want := `hostname: "bad host!" is not a valid value`
	if re.Message != want {
		t.Errorf("message %q, want %q", re.Message, want)
	}
}

func TestParseErrorKeepsListEntryPath(t *testing.T) {
	body := `{"ietf-restconf:errors":{"error":[{"error-type":"protocol","error-tag":"invalid-value",` +
		`"error-message":"Value \"70000\" is out of range.",` +
		`"error-path":"/ietf-interfaces:interfaces/interface[name='a/b]']/ietf-ip:ipv4/mtu"}]}}`
	resp := &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(body))}

	re := parseError(resp).(*Error)
	want := `mtu: Value "70000" is out of range. (path: /ietf-interfaces:interfaces/interface[name='a/b]']/ietf-ip:ipv4/mtu)`
	if re.Message != want {
		t.Errorf("message %q, want %q", re.Message, want)
	}
}

func TestParseErrorUnwrapsDatastoreCopyFraming(t *testing.T) {
	body := `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"operation-failed",` +
		`"error-message":"Internal server error due to sysrepo exception: sr_replace_config failed: ` +
		`SR_ERR_OPERATION_FAILED e1 (profile sr): scheduled traffic needs a transmit queue per traffic class, ` +
		`port has 1 (SR_ERR_OPERATION_FAILED)"}]}}`
	resp := &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader(body))}

	re := parseError(resp).(*Error)
	want := "e1 (profile sr): scheduled traffic needs a transmit queue per traffic class, port has 1"
	if re.Message != want {
		t.Errorf("message %q, want %q", re.Message, want)
	}
}

func TestParseErrorPlainValue(t *testing.T) {
	for _, tc := range []struct{ msg, path, want string }{
		{`Unsatisfied pattern - "192.0.2.0/33" does not match "(([0-9]|[1-9][0-9])\.){3}/(3[0-2])".`, "",
			`"192.0.2.0/33" is not a valid value`},
		{"Invalid union value \"not-an-ip\" - no matching subtype found:\n    ly2 ipv4-address: Failed to store IPv4 address \"not-an-ip\".\n",
			"/ietf-system:system/ntp/server", `server: "not-an-ip" is not a valid value`},
	} {
		e := map[string]any{"error-type": "application", "error-tag": "invalid-value", "error-message": tc.msg}
		if tc.path != "" {
			e["error-path"] = tc.path
		}
		body, _ := json.Marshal(map[string]any{"ietf-restconf:errors": map[string]any{"error": []any{e}}})
		resp := &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(bytes.NewReader(body))}
		if got := parseError(resp).(*Error).Message; got != tc.want {
			t.Errorf("message %q, want %q", got, tc.want)
		}
	}
}
