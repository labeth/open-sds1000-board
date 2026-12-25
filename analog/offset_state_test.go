// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"math"
	"testing"
	"time"

	"github.com/labeth/open-dso-core/hal"
)

// The offset the front end states is the one its DAC gives: an offset the new
// V/div's range does not reach is taken to that range's end, whichever setter
// changes the V/div, behind a probe too, and the preview says so. (10 V set at
// 1 V/div stayed 10 V at 100 mV/div, where the DAC gave 1.6 V: every reading
// was 8.4 V off.)
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func TestOffsetFollowsTheRange(t *testing.T) {
	setters := map[string]func(f *FrontEnd, vdiv, probe float64) error{
		"Set": func(f *FrontEnd, vdiv, probe float64) error {
			c := f.Get(0)
			c.VoltsDiv = vdiv * probe
			p, err := f.Preview(0, c)
			if err != nil {
				return err
			}
			got, err := f.Set(0, c)
			if err == nil && got != p {
				t.Errorf("Preview %+v, Set %+v", p, got)
			}
			return err
		},
		"SetVdivV": func(f *FrontEnd, vdiv, _ float64) error { return f.SetVdivV(0, vdiv) },
		"SetVdiv": func(f *FrontEnd, vdiv, _ float64) error {
			idx, _ := PlanVdiv(vdiv)
			return f.SetVdiv(0, idx)
		},
	}
	for name, set := range setters {
		for _, probe := range []float64{1, 10} {
			for _, tc := range []struct{ off, vdiv, want float64 }{
				{10, .1, 1.6}, {-10, .1, -1.6}, {1, .1, 1}, {10, 2, 10}, {10, .002, 1.6},
			} {
				f := New(&fakeTr{}, func(time.Duration) {}, nil)
				var dac [2]uint16
				f.OnOffset(func(ch int, code uint16) { dac[ch] = code })
				f.SetProbe(0, probe)
				f.SetOffset(0, tc.off)
				if err := set(f, tc.vdiv, probe); err != nil {
					t.Fatal(err)
				}
				if got := f.Get(0).OffsetV / probe; math.Abs(got-tc.want) > 1e-9 {
					t.Errorf("%s, %gx: %g V at %g V/div states %g V, want %g", name, probe, tc.off, tc.vdiv, got, tc.want)
				}
				if _, err := f.Flush(); err != nil {
					t.Fatal(err)
				}
				if got, step := f.OffsetVolts(0, dac[0]), 1/f.OffsetK(0); math.Abs(got-f.OffsetReqV(0)) > step {
					t.Errorf("%s, %gx: the DAC gives %g V, the state says %g", name, probe, got, f.OffsetReqV(0))
				}
			}
		}
	}
}

// A setting that brings both a V/div and an offset within its range has it.
// TRLC-LINKS: REQ-BRD-007
func TestOffsetSetWithItsRange(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	c := hal.Channel{On: true, VoltsDiv: .1, Probe: 1, Impedance: 1e6, OffsetV: .5}
	if _, err := f.Set(0, c); err != nil {
		t.Fatal(err)
	}
	c.VoltsDiv, c.OffsetV = 1, 10
	if got, err := f.Set(0, c); err != nil || got.OffsetV != 10 {
		t.Errorf("%+v, %v; want 10 V", got, err)
	}
}
