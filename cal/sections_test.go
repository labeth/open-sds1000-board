// ENGMODEL-OWNER-UNIT: FU-BRD-CAL

package cal

import (
	"encoding/binary"
	"math"
	"testing"
)

// fullPayload is a de-scrambled payload carrying every section, each with
// its guard and recognisable values.
func fullPayload() []byte {
	p := make([]byte, payloadSize)
	le := binary.LittleEndian
	put32 := func(o int, v uint32) { le.PutUint32(p[o:], v) }
	putF := func(o int, v float32) { put32(o, math.Float32bits(v)) }
	for ch := range 2 {
		for pos := range LanePositions {
			for l := range Lanes {
				put32(offLanes+((ch*LanePositions+pos)*Lanes+l)*4, uint32(int32(ch*100+pos*10-l)))
			}
		}
		for vd := range numVdiv {
			o := offBlockB + (ch*numVdiv+vd)*8
			le.PutUint16(p[o:], uint16(31800+ch*50+vd))
			putF(o+4, 36+float32(vd))
			putF(offTrim+(ch*numVdiv+vd)*4, 1+float32(ch*numVdiv+vd)/100)
		}
	}
	putF(offExt, 154.5)
	putF(offExt+4, 129.9)
	le.PutUint16(p[offExt+0xa:], 32696)
	le.PutUint16(p[offExt+0xc:], 32763)
	for k := range PipeTimebases {
		for j := range 3 {
			put32(offPipe+(k*3+j)*4, uint32(k*10+j))
		}
	}
	for m := range 2 {
		for k := range HorizTimebases {
			put32(offHoriz+(m*HorizTimebases+k)*8, uint32(m*1000+k))
			put32(offHDelay+(m*HorizTimebases+k)*4, uint32(-k-m*100))
		}
	}
	put32(offHDMagic, hdelayMagic)
	p[offFPGAID] = 0x51
	copy(p[offSerial:], "SDS1TEST000001")
	copy(p[offBWCode:], "ABCDEFGHIJKLMNOP")
	put32(offBWGuard, 0x18)
	put32(offBWSum, -byteSum(p[offBWGuard:offBWCode+16]))
	for _, g := range []int{guardBlockA, guardBlockB, guardTrim, guardPipe, guardHoriz, guardSerial} {
		put32(g, guardWord)
	}
	return p
}

// TRLC-LINKS: REQ-BRD-002
func TestParseEverySection(t *testing.T) {
	tab, err := Parse(buildBlob(t, fullPayload()))
	if err != nil {
		t.Fatal(err)
	}
	s := tab.Sections
	if !s.HasLanes || !s.HasTrig || !s.HasTrim || !s.HasPipe || !s.HasHoriz || !s.HasHDelay {
		t.Fatalf("sections missing: %+v", s)
	}
	if got := s.Lanes[1][7][9]; got != 100+70-9 {
		t.Errorf("lane offset C2 position 7 lane 9 = %d", got)
	}
	if r := s.Trig[1][11]; r.Zero != 31800+50+11 || r.Gain != 47 {
		t.Errorf("Block B C2 vd11 = %+v", r)
	}
	if s.Ext != (ExtTrig{Gain: 154.5, Gain5: 129.9, Zero: 32696, Zero5: 32763}) {
		t.Errorf("EXT = %+v", s.Ext)
	}
	if got := tab.GainTrim(1, 5); math.Abs(got-1.17) > 1e-6 {
		t.Errorf("trim C2 vd5 = %g, want 1.17", got)
	}
	if s.Pipe[7] != [3]int32{70, 71, 72} {
		t.Errorf("pipe delay 7 = %v", s.Pipe[7])
	}
	if s.Horiz[1][32] != [2]int32{1032, 0} || s.HDelay[1][32] != -132 || s.FPGAID != 0x51 {
		t.Errorf("horizontal tables: %v %d %#x", s.Horiz[1][32], s.HDelay[1][32], s.FPGAID)
	}
	if s.Serial != "SDS1TEST000001" || s.BWCode != "ABCDEFGHIJKLMNOP" {
		t.Errorf("serial %q, bandwidth code %q", s.Serial, s.BWCode)
	}
}

// A section without its guard is absent, as the factory app skips it; a
// trim out of the factory's range is no trim. Block A still loads.
// TRLC-LINKS: REQ-BRD-002
func TestSectionWithoutGuardIsAbsent(t *testing.T) {
	p := fullPayload()
	for _, g := range []int{guardBlockB, guardPipe, guardHoriz, guardSerial} {
		binary.LittleEndian.PutUint32(p[g:], 0)
	}
	binary.LittleEndian.PutUint32(p[offHDMagic:], 0)
	binary.LittleEndian.PutUint32(p[offTrim+4*3:], math.Float32bits(2.5))
	p[offBWCode] ^= 1 // the bandwidth record's own checksum fails
	tab, err := Parse(buildBlob(t, p))
	if err != nil {
		t.Fatal(err)
	}
	s := tab.Sections
	if s.HasTrig || s.HasPipe || s.HasHoriz || s.HasHDelay || s.Serial != "" || s.BWCode != "" {
		t.Errorf("a section without its guard was taken: %+v", s)
	}
	if s.HasTrim || tab.GainTrim(0, 0) != 1 || tab.GainTrim(1, 11) != 1 {
		t.Errorf("an out-of-range trim table was taken: %v", s.Trim)
	}
	if !s.HasLanes {
		t.Error("the lane offsets share Block A's guard and are present")
	}
}

// The compiled defaults carry no trim: every reading at its nominal scale.
// TRLC-LINKS: REQ-BRD-002
func TestDefaultsTrimIsOne(t *testing.T) {
	d := Defaults()
	for ch := range 2 {
		for vd := range numVdiv {
			if d.GainTrim(ch, vd) != 1 {
				t.Fatalf("default trim C%d vd%d = %g", ch+1, vd, d.GainTrim(ch, vd))
			}
		}
	}
	if d.GainTrim(2, 0) != 1 || d.GainTrim(0, -1) != 1 {
		t.Error("an index out of range must read as no trim")
	}
}
