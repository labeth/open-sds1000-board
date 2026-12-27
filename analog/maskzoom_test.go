// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"testing"
	"time"

	"github.com/labeth/open-dso-core/engine"
	"github.com/labeth/open-dso-core/hal"
	"github.com/labeth/open-dso-core/sample"
)

// A mask failure keeps the display zoom of the V/div it was taken at, whatever
// the probe: the ladder and the setting are both at the probe's tip.
// TRLC-LINKS: REQ-BRD-001
func TestAMaskFailureKeepsTheZoomBehindAProbe(t *testing.T) {
	frame := func(spike uint8) *sample.Frame {
		codes := make([]uint8, 100)
		for i := range codes {
			codes[i] = 120
		}
		codes[60] = spike
		return &sample.Frame{
			Traces:  []sample.Trace{{Format: sample.Format8, Codes8: codes, Valid: len(codes), CodesPerDiv: 25, Scale: sample.Scale{Zero: 128, PerCode: 1}}},
			SampleS: 1e-9, WinPoints: len(codes), TriggerAt: 50, Snapshot: sample.Settings{TdivS: 1e-8},
		}
	}
	for _, tc := range []struct{ probe, vdiv, zoom float64 }{
		{1, .002, 5}, {1, .02, 1}, {10, .02, 5}, {10, .05, 2}, {10, .2, 1}, {10, .5, 1}, {100, .2, 5}, {100, 2, 1},
	} {
		f := New(&fakeTr{}, func(time.Duration) {}, nil)
		if _, err := f.Set(0, hal.Channel{On: true, Probe: tc.probe, VoltsDiv: tc.vdiv, Coupling: hal.DC, Impedance: 1e6}); err != nil {
			t.Fatal(err)
		}
		x := engine.NewFrameMask()
		x.SetFrontEnd(f)
		x.SetMask(engine.MaskFromFrame(frame(120), 0, .5, 0, 0, 10))
		x.SetMaskMode(engine.MaskTest)
		x.Test(frame(200), .5, false, engine.MaskBasis{})
		got := x.MaskFails()
		if len(got) != 1 {
			t.Fatalf("%gx, %g V/div: %d failures", tc.probe, tc.vdiv, len(got))
		}
		if z := got[0].Zoom[0]; z != tc.zoom {
			t.Errorf("%gx, %g V/div: zoom %g, want %g", tc.probe, tc.vdiv, z, tc.zoom)
		}
	}
}
