// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"math"
	"testing"
)

// The one-channel mode's relay word (DL+ spec 06 section 5, CML+ spec 06
// section 3): bit 7 of both channel bytes set for C1, clear for C2, the
// other path at the shown channel's detent and gain; its offset DAC mirrors
// the shown channel's volts while the mode lasts, a request of its own
// waits for the mode's end, and the end restores its own path. Nothing is
// written twice.
// TRLC-LINKS: REQ-BRD-014
func TestQuadRelayAndMirror(t *testing.T) {
	tr := &fakeTr{}
	fe := newFE(tr)
	type staged struct {
		ch   int
		code uint16
	}
	var st []staged
	fe.OnOffset(func(ch int, code uint16) { st = append(st, staged{ch, code}) })
	if err := setVdiv(fe, 0, 5); err != nil { // C1 100 mV (sensitive, gain 12), C2 at boot 1 V
		t.Fatal(err)
	}
	fe.SetOffset(0, .1)
	fe.SetOffset(1, -.5)
	ownC2 := fe.OffsetCode(1, -.5)
	st, tr.ops = nil, nil
	fe.SetQuad(true, 0)
	if _, err := fe.Flush(); err != nil {
		t.Fatal(err)
	}
	// C1: 0x29|0x80, C2 at C1's detent: 0x29|0x80
	if w, _ := lastRelay(tr); w != 0x70a9a9 {
		t.Fatalf("C1's mode: relay word %#06x, want 0x70a9a9", w)
	}
	if g := tr.ops[len(tr.ops)-1]; g.kind != "gain" || g.ch1 != 12 || g.ch2 != 12 {
		t.Fatalf("C1's mode: gain %+v, want both at C1's 12", g)
	}
	if len(st) != 1 || st[0] != (staged{1, fe.mirrorCode(0, .1)}) {
		t.Fatalf("C1's mode staged %+v, want C2 mirroring C1's 0.1 V", st)
	}
	// the shown channel's offset moves both paths; the other's waits
	st = nil
	fe.SetOffset(0, .2)
	fe.SetOffset(1, .3)
	if len(st) != 2 || st[0].ch != 0 || st[1] != (staged{1, fe.mirrorCode(0, .2)}) {
		t.Fatalf("offsets in C1's mode staged %+v", st)
	}
	st, tr.ops = nil, nil
	fe.SetQuad(true, 0)
	if fe.Pending() {
		t.Fatal("the same mode again is due a write")
	}
	fe.SetQuad(false, 0)
	if _, err := fe.Flush(); err != nil {
		t.Fatal(err)
	}
	if w, _ := lastRelay(tr); w != 0x70ad29 {
		t.Fatalf("the mode's end: relay word %#06x, want 0x70ad29", w)
	}
	if len(st) != 1 || st[0] != (staged{1, fe.OffsetCode(1, .3)}) || st[0].code == ownC2 {
		t.Fatalf("the mode's end staged %+v, want C2's own 0.3 V", st)
	}
	// C2's mode: both bit 7s clear, C1's path at C2's detent
	if err := setVdiv(fe, 1, 5); err != nil {
		t.Fatal(err)
	}
	if err := setVdiv(fe, 0, BootDetent); err != nil {
		t.Fatal(err)
	}
	fe.SetQuad(true, 1)
	if _, err := fe.Flush(); err != nil {
		t.Fatal(err)
	}
	if w, _ := lastRelay(tr); w != 0x702929 {
		t.Fatalf("C2's mode: relay word %#06x, want 0x702929", w)
	}
	if on, ch := fe.Quad(); !on || ch != 1 {
		t.Fatalf("Quad() = %v %d", on, ch)
	}
}

// With one channel on, the other's offset DAC mirrors the shown channel's, on its scale: its
// own offset is still the one asked for, until and after the mode's end.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-014
func TestTheHiddenChannelKeepsItsOffset(t *testing.T) {
	fe := newFE(&fakeTr{})
	var dac [2]uint16
	fe.OnOffset(func(ch int, code uint16) { dac[ch] = code })
	if err := setVdiv(fe, 0, 5); err != nil { // C1 100 mV/div, C2 1 V/div
		t.Fatal(err)
	}
	fe.SetOffset(0, 1)
	fe.SetOffset(1, -2)
	for _, on := range []bool{true, false} {
		fe.SetQuad(on, 0)
		if _, err := fe.Flush(); err != nil {
			t.Fatal(err)
		}
		for ch, want := range [2]float64{1, -2} {
			if got := fe.StagedOffsetV(ch, dac[ch]); math.Abs(got-want) > .011 {
				t.Errorf("one channel on %v: C%d's offset reads %.3f V, asked for %g", on, ch+1, got, want)
			}
		}
	}
}
