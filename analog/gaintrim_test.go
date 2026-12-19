// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"testing"

	"github.com/labeth/open-sds1000-board/cal"
)

// The front end's gain trim is the calibration file's for the analog range
// a detent runs: the zoomed 2 and 5 mV/div take the 10 mV range's; a V/div
// off the ladder has none.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-006
func TestGainTrimFollowsTheAnalogRange(t *testing.T) {
	tab := cal.Defaults()
	for ch := range 2 {
		for vd := range tab.Trim[ch] {
			tab.Trim[ch][vd] = 1 + float64(ch*20+vd)/100
		}
	}
	f := New(nil, nil, tab)
	for _, c := range []struct {
		ch   int
		vdiv float64
		want float64
	}{
		{0, 0.01, 1.02},
		{0, 0.002, 1.02},
		{0, 0.005, 1.02},
		{0, 0.1, 1.05},
		{1, 0.5, 1.27},
		{1, 10, 1.31},
		{0, 0.3, 1},
	} {
		if got := f.GainTrim(c.ch, c.vdiv); got != c.want {
			t.Errorf("C%d at %g V/div: trim %g, want %g", c.ch+1, c.vdiv, got, c.want)
		}
	}
}
