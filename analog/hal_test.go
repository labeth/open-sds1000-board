// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/labeth/open-dso-core/hal"
)

// The front end as hal.FrontEnd speaks volts at the probe tip: the ladder
// is the detents times the probe, Set changes only what differs, a V/div off
// the ladder is refused, and a probe change keeps the BNC settings.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007, REQ-BRD-009
func TestFrontEndAsHAL(t *testing.T) {
	tr := &fakeTr{}
	f := New(tr, func(time.Duration) {}, nil)
	var staged []uint16
	f.OnOffset(func(_ int, c uint16) { staged = append(staged, c) })
	c := f.Get(1)
	if c.VoltsDiv != 1 || c.Probe != 1 || c.OffsetV != 0 || c.Coupling != hal.DC || c.BWLimit != 0 {
		t.Fatalf("boot channel %+v", c)
	}
	if l := f.Ladder(1); len(l) != len(Detents) || l[0].VoltsDiv != 0.002 || l[0].Zoom != 5 {
		t.Fatalf("ladder %+v", l)
	}
	if _, err := f.Set(1, c); err != nil || len(tr.ops) != 0 || len(staged) != 0 {
		t.Fatalf("an unchanged Set wrote: %v ops %d offsets %d", err, len(tr.ops), len(staged))
	}
	c.Probe, c.VoltsDiv, c.OffsetV = 10, 5, 2
	got, err := f.Set(1, c)
	if err != nil || got.VoltsDiv != 5 || f.VdivV(1) != 0.5 || f.OffsetReqV(1) != 0.2 || got.OffsetV != 2 {
		t.Fatalf("10x, 5 V/div, 2 V at the tip: %+v %v (BNC %v V/div, %v V)", got, err, f.VdivV(1), f.OffsetReqV(1))
	}
	c.VoltsDiv = 3
	var r *hal.Refusal
	if _, err := f.Set(1, c); !errors.As(err, &r) {
		t.Fatalf("3 V/div at 10x: %v, want a refusal", err)
	}
	g := f.OffsetGrid(1)
	if g.Step <= 0 || g.Min >= g.Max || got.OffsetV < g.Min || got.OffsetV > g.Max {
		t.Fatalf("offset grid %+v", g)
	}
	if f.RangeV(0) != 1 {
		t.Fatalf("C1's range %v V/div", f.RangeV(0))
	}
	_ = f.SetVdivV(0, 0.005)
	if f.RangeV(0) != 0.01 || f.VdivV(0) != 0.005 {
		t.Fatalf("5 mV/div: range %v", f.RangeV(0))
	}
}

// The front end names the factory table's author and refuses a
// self-calibration it does not have.
// TRLC-LINKS: REQ-BRD-001
func TestFrontEndCalibrationAsHAL(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	for source, want := range map[string]hal.CalSource{
		"defaults": {Source: "defaults"},
		"file":     {Source: "file", Author: "vendor", Valid: true},
		"backup":   {Source: "backup", Author: "vendor", Valid: true},
	} {
		tab := *f.tab
		tab.Source = source
		if c := New(&fakeTr{}, func(time.Duration) {}, &tab).Calibration(); c != want {
			t.Errorf("calibration %+v, want %+v", c, want)
		}
	}
	if _, err := f.SelfCal(context.Background(), nil); err == nil {
		t.Error("self-calibration accepted")
	} else if _, ok := hal.AsRefusal(err); !ok {
		t.Errorf("self-calibration: %v, want a refusal", err)
	}
}

// Preview says what Set applies, and applies nothing: across probes,
// ladder steps, offsets past the tier's range, couplings and the bandwidth
// limit, and a V/div off the ladder refused by both.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007, REQ-BRD-008, REQ-BRD-009
func TestPreviewIsSet(t *testing.T) {
	tr := &fakeTr{}
	f := New(tr, func(time.Duration) {}, nil)
	for _, probe := range []float64{1, 10} {
		for i, d := range Detents {
			for _, off := range []float64{0, 0.3, -2.5, 50} {
				for _, cpl := range []hal.Coupling{hal.DC, hal.AC, hal.GND} {
					c := f.Get(i % 2)
					c.Probe, c.VoltsDiv, c.OffsetV, c.Coupling = probe, d.VdivV*probe, off*probe, cpl
					c.BWLimit = float64(i%3) * 1e7
					c.On = i%4 != 1
					before, ops := f.Get(i%2), len(tr.ops)
					want, err := f.Preview(i%2, c)
					if err != nil {
						t.Fatalf("Preview(%+v): %v", c, err)
					}
					if f.Get(i%2) != before || len(tr.ops) != ops {
						t.Fatalf("Preview(%+v) applied something", c)
					}
					got, err := f.Set(i%2, c)
					if err != nil || got != want {
						t.Fatalf("Set(%+v) = %+v, %v; Preview said %+v", c, got, err, want)
					}
				}
			}
		}
	}
	c := f.Get(0)
	c.VoltsDiv = 3 * c.Probe
	_, perr := f.Preview(0, c)
	_, serr := f.Set(0, c)
	if _, ok := hal.AsRefusal(perr); !ok {
		t.Errorf("Preview of a V/div off the ladder: %v", perr)
	}
	if _, ok := hal.AsRefusal(serr); !ok {
		t.Errorf("Set of a V/div off the ladder: %v", serr)
	}
}

// A channel turned off reads back off, which is how the engine's request
// names only the channels on (the one-channel mode plans on that); the
// hardware records both, so it writes nothing.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-014
func TestChannelOnReadsBack(t *testing.T) {
	tr := &fakeTr{}
	f := New(tr, func(time.Duration) {}, nil)
	if !f.Get(0).On || !f.Get(1).On {
		t.Fatal("a channel starts off")
	}
	c := f.Get(1)
	c.On = false
	ops := len(tr.ops)
	got, err := f.Set(1, c)
	if err != nil || got.On || f.Get(1).On || !f.Get(0).On {
		t.Fatalf("C2 off: Set gave %+v, %v; Get C1 %v C2 %v", got, err, f.Get(0).On, f.Get(1).On)
	}
	if len(tr.ops) != ops {
		t.Fatalf("turning C2 off wrote %v", tr.ops[ops:])
	}
	c.On = true
	if got, err := f.Set(1, c); err != nil || !got.On || !f.Get(1).On {
		t.Fatalf("C2 back on: %+v, %v", got, err)
	}
}
