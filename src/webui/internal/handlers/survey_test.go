// SPDX-License-Identifier: MIT

package handlers

import (
	"strings"
	"testing"
)

func TestSurveyLeavesOutSubGHz(t *testing.T) {
	svg := string(renderSurveySVG([]surveyChanJSON{
		{Frequency: 915, ActiveTime: 100},
		{Frequency: 2412, ActiveTime: 100},
		{Frequency: 5180, ActiveTime: 100},
	}))
	if strings.Contains(svg, ">915<") {
		t.Error("915 MHz is on the axis")
	}
	for _, ch := range []string{">1<", ">36<"} {
		if !strings.Contains(svg, ch) {
			t.Errorf("channel %s missing", ch)
		}
	}
	if renderSurveySVG([]surveyChanJSON{{Frequency: 902}}) != "" {
		t.Error("a sub-GHz only survey draws a chart")
	}
}
