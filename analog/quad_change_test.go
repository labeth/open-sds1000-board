// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"testing"
	"time"
)

// Going from C1 alone to C2 alone in one step puts C2 on its own offset and
// C1's converters on C2's, and back. (C2's DAC kept the code that mirrored C1,
// 5 V off, on half of the converters.)
// TRLC-LINKS: REQ-BRD-014, REQ-BRD-007
func TestOneChannelModeChangesChannel(t *testing.T) {
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	var dac [2]uint16
	f.OnOffset(func(ch int, code uint16) { dac[ch] = code })
	f.SetOffset(0, 3)
	f.SetOffset(1, -2)
	req := [2]float64{3, -2}
	for i, ch := range []int{0, 1, 0, 1} {
		f.SetQuad(true, ch)
		if i == 2 { // with a V/div of the hidden channel in the same step
			if err := f.SetVdivV(1, 2); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.Flush(); err != nil {
			t.Fatal(err)
		}
		if own, other := f.OffsetCode(ch, req[ch]), f.mirrorCode(ch, req[ch]); dac[ch] != own || dac[1-ch] != other {
			t.Errorf("step %d, C%d alone: its DAC %d, want %d; the other's %d, want %d", i, ch+1, dac[ch], own, dac[1-ch], other)
		}
	}
	f.SetQuad(false, 0)
	if _, err := f.Flush(); err != nil {
		t.Fatal(err)
	}
	for ch, v := range req {
		if want := f.OffsetCode(ch, v); dac[ch] != want {
			t.Errorf("both on: C%d's DAC %d, want %d", ch+1, dac[ch], want)
		}
	}
}
