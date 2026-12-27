// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"math"
	"testing"
)

// A probe factor is 1 to 10000, whoever sets it.
// TRLC-LINKS: REQ-BRD-009
func TestProbeOK(t *testing.T) {
	for x, want := range map[float64]bool{1: true, 2.5: true, 20: true, 1000: true, MaxProbe: true, .5: false, 0: false, -10: false, 1e5: false, math.Inf(1): false, math.NaN(): false} {
		if ProbeOK(x) != want || (*FrontEnd)(nil).ProbeOK(x) != want {
			t.Errorf("factor %g is taken: %v, want %v", x, ProbeOK(x), want)
		}
	}
}
