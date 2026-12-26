// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"errors"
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

// failingTr is a front end's SPI that fails while down.
type failingTr struct {
	fakeTr
	down bool
}

func (t *failingTr) WriteGain(ch2, ch1 uint8) error {
	if t.down {
		return errors.New("spi: input/output error")
	}
	return t.fakeTr.WriteGain(ch2, ch1)
}

// A write the front end's SPI refused is written again, the offset's DAC with
// it: the range set is the range the hardware runs.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func TestAFailedWriteIsWrittenAgain(t *testing.T) {
	tr := &failingTr{}
	f := New(tr, func(time.Duration) {}, nil)
	staged := 0
	f.OnOffset(func(int, uint16) { staged++ })
	if _, err := f.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.SetVdivV(0, .1); err != nil {
		t.Fatal(err)
	}
	tr.down, tr.ops, staged = true, nil, 0
	for range 2 {
		if _, err := f.Flush(); err == nil || !f.Pending() || staged != 0 {
			t.Fatalf("a failed write: %v, due %v, %d offsets staged", err, f.Pending(), staged)
		}
	}
	tr.down, tr.ops = false, nil
	if wrote, err := f.Flush(); !wrote || err != nil || f.Pending() || len(tr.ops) == 0 || staged != 1 {
		t.Errorf("then: wrote %v, %v, due %v, %d words, %d offsets staged", wrote, err, f.Pending(), len(tr.ops), staged)
	}
	if wrote, _ := f.Flush(); wrote {
		t.Error("written twice")
	}
}

// The offsets offered are the ones the range takes, behind a probe too, and 0 V
// is one of them. (The attenuated ranges offered about -553 to +102 V.)
// TRLC-LINKS: REQ-BRD-007
func TestOffsetsOfferedAreTheRanges(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	for _, probe := range []float64{1, 10} {
		f.SetProbe(0, probe)
		for _, c := range []struct{ vdiv, most float64 }{{.1, 1.6}, {1, 40}} {
			if err := f.SetVdivV(0, c.vdiv); err != nil {
				t.Fatal(err)
			}
			g, most := f.OffsetGrid(0), c.most*probe
			if g.Max > most+1e-9 || g.Min < -most-1e-9 || g.Max < most-2*g.Step || g.Min > -most+2*g.Step {
				t.Errorf("%g V/div %gx: %g to %g V offered, want +-%g", c.vdiv, probe, g.Min, g.Max, most)
			}
			if z := g.Snap(0); math.Abs(z) > 1e-9 {
				t.Errorf("%g V/div %gx: 0 V snaps to %g", c.vdiv, probe, z)
			}
		}
	}
}

// From a V/div change to its Flush the offset read of the staged code is that
// of the new V/div already, zero trims and all. (The old code was read on the
// new detent's zero: for one picture the trace stood up to 2 divisions off.)
// TRLC-LINKS: REQ-BRD-007
func TestTheStagedOffsetIsOfTheVdivSet(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	for d := range Detents { // each detent's zero of its own, as calibrated
		f.tab.Rec[0][d].Zero += int16(60 * (d % 3))
	}
	var dac uint16
	f.OnOffset(func(ch int, code uint16) {
		if ch == 0 {
			dac = code
		}
	})
	f.SetOffset(0, .1)
	misread := 0.0
	for _, vdiv := range []float64{5, .5, .02, 1, .1, 5} {
		if err := f.SetVdivV(0, vdiv); err != nil {
			t.Fatal(err)
		}
		before := f.StagedOffsetV(0, dac)
		misread = max(misread, math.Abs(f.OffsetVolts(0, dac)-.1))
		if _, err := f.Flush(); err != nil {
			t.Fatal(err)
		}
		after := f.StagedOffsetV(0, dac)
		if before != after || math.Abs(after-.1) > 1/f.OffsetK(0) {
			t.Errorf("%g V/div: %g V before the flush, %g V after, want 0.1 V", vdiv, before, after)
		}
	}
	if misread < .1 {
		t.Errorf("the detents' zeros differ by %g V: no test", misread)
	}
}

// An offset turned while a V/div goes to the hardware is the one staged last.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func TestAnOffsetTurnedDuringAVdivStays(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	var dac uint16
	f.OnOffset(func(ch int, code uint16) {
		if ch == 0 {
			dac = code
		}
	})
	f.SetOffset(0, .1)
	turn := false
	f.OnVdiv(func(int, float64, float64, float64) {
		if turn {
			f.SetOffset(0, .3)
		}
	})
	if err := f.SetVdivV(0, .1); err != nil {
		t.Fatal(err)
	}
	turn = true
	if _, err := f.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := f.OffsetVolts(0, dac); math.Abs(got-.3) > .01 {
		t.Errorf("the DAC gives %.3f V, asked for 0.3", got)
	}
}

// A new zero reaches the DAC of a channel whose offset nobody set, once a V/div has staged
// it: the trace stayed off by the old zero and the page read an offset.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
func TestANewZeroIsStagedWithoutAnOffset(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	var dac [2]uint16
	n := 0
	f.OnOffset(func(ch int, code uint16) { dac[ch] = code; n++ })
	f.SetZeroTrim(&ZeroTrim{VdivV: []float64{1}, C1V: []float64{.1}, C2V: []float64{0}})
	if n != 0 {
		t.Fatal("a zero staged a channel still at the offset of the boot")
	}
	if err := f.SetVdivV(0, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Flush(); err != nil {
		t.Fatal(err)
	}
	f.SetZeroTrim(&ZeroTrim{VdivV: []float64{1}, C1V: []float64{-.2}, C2V: []float64{0}})
	if want := f.OffsetCode(0, 0); dac[0] != want || f.StagedOffsetV(0, dac[0]) > .01 {
		t.Errorf("the DAC holds %d, the new zero is %d: offset %.2f V", dac[0], want, f.StagedOffsetV(0, dac[0]))
	}
}
