package handlers

import "testing"

func TestNextSlotAfterInstall(t *testing.T) {
	d := softwareData{
		BootOrder: []string{"primary", "secondary", "net"},
		Slots: []slotEntry{
			{Name: "secondary", Version: "v1", Booted: true},
			{Name: "primary", Version: "v2"},
		},
	}
	if n := d.NextSlot(); n == nil || n.Name != "primary" {
		t.Fatalf("next slot: %+v", n)
	}
	if o := d.OtherSlots(); len(o) != 0 {
		t.Errorf("slot awaiting reboot listed as out of date: %+v", o)
	}

	d.BootOrder = []string{"secondary", "primary", "net"}
	if n := d.NextSlot(); n != nil {
		t.Errorf("booted slot boots next, got %+v", n)
	}
	if o := d.OtherSlots(); len(o) != 1 || o[0].Name != "primary" {
		t.Errorf("out of date: %+v", o)
	}
}
