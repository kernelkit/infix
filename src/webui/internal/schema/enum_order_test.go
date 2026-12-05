// SPDX-License-Identifier: MIT

package schema

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const enumOrderYang = `
module test-enum {
  yang-version 1.1;
  namespace "urn:test:enum";
  prefix te;

  container box {
    leaf proto {
      type enumeration { enum tcp; enum udp; enum sctp; enum dccp; }
    }
    leaf mixed {
      type union {
        type enumeration { enum none; enum all; }
        type uint8;
      }
    }
  }
}
`

func TestEnumOptionsInModelOrder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test-enum.yang"), []byte(enumOrderYang), 0644); err != nil {
		t.Fatal(err)
	}
	mgr, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]string{
		"/test-enum:box/proto": {"tcp", "udp", "sctp", "dccp"},
		"/test-enum:box/mixed": {"none", "all"},
	} {
		var got []string
		for _, o := range OptionsFor(mgr, path) {
			got = append(got, o.Label)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
