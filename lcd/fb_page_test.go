// ENGMODEL-OWNER-UNIT: FU-BRD-LCD

package lcd

import (
	"encoding/binary"
	"testing"
)

// The page the start screen left on show is the one not drawn into first.
// TRLC-LINKS: REQ-BRD-003
func TestThePageOnShowIsRead(t *testing.T) {
	for _, c := range []struct{ yoffset, pages, want int }{{0, 2, 0}, {H, 2, 1}, {0, 1, 0}, {H, 1, 0}} {
		fb := &FB{pages: c.pages}
		binary.LittleEndian.PutUint32(fb.vinfo[offYoffset:], uint32(c.yoffset))
		if got := fb.shownPage(); got != c.want {
			t.Errorf("row %d of %d pages: page %d, want %d", c.yoffset, c.pages, got, c.want)
		}
	}
}
