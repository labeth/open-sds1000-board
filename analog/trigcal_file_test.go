// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"math"
	"testing"

	"github.com/labeth/open-sds1000-board/cal"
)

// fileTab is a calibration table whose Block B gives each channel zero
// code z[ch] and gain g[ch] on every range.
func fileTab(z, g [2]float64) *cal.Table {
	tab := cal.Defaults()
	tab.HasTrig = true
	for ch := range 2 {
		for vd := range tab.Trig[ch] {
			tab.Trig[ch][vd] = cal.TrigRec{Zero: uint16(z[ch]), Gain: float32(g[ch])}
		}
	}
	return tab
}

// A unit's Block B sets its trigger cal: the slope 25·gain codes a volt,
// the zero the file's less the factory's fixed shift. A file the
// comparator does not match, or one without Block B, leaves the measured
// fit.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-010
func TestTriggerCalFromTheFile(t *testing.T) {
	f := New(nil, nil, fileTab([2]float64{31437 + vendorZeroShift + 20, 32600}, [2]float64{37, 36}))
	f.idx = [2]int{4, 4}
	zero, cpv := f.TrigCalActive(0)
	if math.Abs(zero-(31437+20)) > 1 || math.Abs(cpv-925) > 1e-3 {
		t.Errorf("C1 cal from the file: zero %g, %g codes/V; want 31457, 925", zero, cpv)
	}
	if got := f.TrigCode(0.5, 0); math.Abs(got-(31457-925*0.5)) > 1 {
		t.Errorf("C1 0.5 V level: code %g", got)
	}
	if zero, cpv := f.TrigCalActive(1); zero != globalFit.Zero || cpv != globalFit.CPV {
		t.Errorf("C2's file zero is 700 codes off the comparator: %g, %g; want the fit", zero, cpv)
	}
	g := New(nil, nil, cal.Defaults())
	if zero, cpv := g.TrigCalActive(0); zero != globalFit.Zero || cpv != globalFit.CPV {
		t.Errorf("no Block B: %g, %g; want the fit", zero, cpv)
	}
}
