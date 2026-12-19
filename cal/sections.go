// ENGMODEL-OWNER-UNIT: FU-BRD-CAL

package cal

import (
	"encoding/binary"
	"math"
	"strings"
)

// The payload's sections after Block A (spec 10 §3.2). The factory app
// applies a section only when the guard word after it is present; so does
// this loader, and a section without its guard is reported absent.
const (
	guardWord = 0x0000dcba

	offLanes    = 0x0c0 // ADC lane offsets: 2 ch × 8 offset positions × 10 lanes × i32
	guardBlockA = 0x5c0 // Block A and the lane offsets
	offBlockB   = 0x5c4 // trigger-level calibration: 24 records of 8 bytes
	offExt      = 0x684 // EXT and EXT/5 trigger-level calibration
	guardBlockB = 0x694
	offTrim     = 0x698 // digital gain trims: 2 ch × 12 × f32
	guardTrim   = 0x6f8
	offPipe     = 0x6fc // sample-pipeline delay: 8 × {A, B, C} i32
	guardPipe   = 0x75c
	offHoriz    = 0x760 // horizontal position: 2 modes × 33 timebases × {a, b} i32
	guardHoriz  = 0x970
	offHDMagic  = 0x974 // 0x12345678 when the horizontal delay tables are present
	offFPGAID   = 0x978
	offHDelay   = 0x97c // horizontal delay: 2 modes × 33 timebases × i32
	offSerial   = 0xa8c // 18-byte string, 2 pad bytes
	guardSerial = 0xaa0
	offBWSum    = 0xaa4 // checksum over the bandwidth-option record
	offBWGuard  = 0xaa8 // 0x18
	offBWCode   = 0xaac // 16 ASCII characters

	hdelayMagic = 0x12345678

	// Lane offset geometry.
	LanePositions = 8  // offset-DAC positions Self Cal measures at
	Lanes         = 10 // converter lanes of the factory FPGA
	// Timebases of the horizontal tables.
	HorizTimebases = 33
	// PipeTimebases is the fastest timebases the pipeline delay covers.
	PipeTimebases = 8

	// The range a digital gain trim may take: the factory Self Cal steps it
	// within 0.7–1.3; a value outside is not a trim.
	trimMin, trimMax = 0.7, 1.3
)

// TrigRec is one (channel, V/div) trigger-level calibration (Block B,
// spec 10 §3.1): the factory app sets the level DAC to
// Zero + level·Gain/scale.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-010
type TrigRec struct {
	Zero uint16
	Gain float32
}

// ExtTrig is the external trigger input's level calibration, for the
// input direct and through its ÷5 attenuator.
// TRLC-LINKS: REQ-BRD-002
type ExtTrig struct {
	Gain, Gain5 float32
	Zero, Zero5 uint16
}

// Sections is the calibration file past Block A, each part with whether
// the file carries it (its guard present and its values sane).
// TRLC-LINKS: REQ-BRD-002
type Sections struct {
	// Lanes is each lane's offset from lane 0, in converter codes, per
	// channel and offset-DAC position.
	Lanes    [2][LanePositions][Lanes]int32
	HasLanes bool

	Trig    [2][numVdiv]TrigRec
	Ext     ExtTrig
	HasTrig bool

	// Trim is the digital gain trim per channel and V/div, nominal 1: the
	// factory FPGA multiplies the converter codes by it.
	Trim    [2][numVdiv]float64
	HasTrim bool

	// Pipe is the sample-pipeline delay {A, B, C} of the fastest timebases.
	Pipe    [PipeTimebases][3]int32
	HasPipe bool

	// Horiz is the horizontal position calibration {a, b} of the two
	// acquisition modes (interleaved, normal) per timebase; HDelay the
	// horizontal delay of each, taken with the FPGA whose ID is FPGAID.
	Horiz     [2][HorizTimebases][2]int32
	HasHoriz  bool
	HDelay    [2][HorizTimebases]int32
	FPGAID    uint8
	HasHDelay bool

	Serial string // "" when absent
	BWCode string // the bandwidth-option code; "" when absent
}

// TRLC-LINKS: REQ-BRD-002
func parseSections(p []byte) Sections {
	var s Sections
	u32 := func(o int) uint32 { return binary.LittleEndian.Uint32(p[o:]) }
	i32 := func(o int) int32 { return int32(u32(o)) } //nolint:gosec // G115: the word is a two's-complement i32 on disk
	f32 := func(o int) float32 { return math.Float32frombits(u32(o)) }
	u16 := func(o int) uint16 { return binary.LittleEndian.Uint16(p[o:]) }
	guard := func(o int) bool { return u32(o) == guardWord }

	if guard(guardBlockA) {
		for ch := range 2 {
			for pos := range LanePositions {
				for l := range Lanes {
					s.Lanes[ch][pos][l] = i32(offLanes + ((ch*LanePositions+pos)*Lanes+l)*4)
				}
			}
		}
		s.HasLanes = true
	}
	if guard(guardBlockB) {
		ok := true
		for ch := range 2 {
			for vd := range numVdiv {
				o := offBlockB + (ch*numVdiv+vd)*8
				r := TrigRec{Zero: u16(o), Gain: f32(o + 4)}
				ok = ok && r.Gain > 0 && !math.IsInf(float64(r.Gain), 0)
				s.Trig[ch][vd] = r
			}
		}
		s.Ext = ExtTrig{Gain: f32(offExt), Gain5: f32(offExt + 4), Zero: u16(offExt + 0xa), Zero5: u16(offExt + 0xc)}
		s.HasTrig = ok
	}
	if guard(guardTrim) {
		ok := true
		for ch := range 2 {
			for vd := range numVdiv {
				v := float64(f32(offTrim + (ch*numVdiv+vd)*4))
				ok = ok && v >= trimMin && v <= trimMax
				s.Trim[ch][vd] = v
			}
		}
		s.HasTrim = ok
	}
	if !s.HasTrim {
		s.Trim = unitTrims()
	}
	if guard(guardPipe) {
		for k := range PipeTimebases {
			for j := range 3 {
				s.Pipe[k][j] = i32(offPipe + (k*3+j)*4)
			}
		}
		s.HasPipe = true
	}
	if guard(guardHoriz) {
		for m := range 2 {
			for k := range HorizTimebases {
				o := offHoriz + (m*HorizTimebases+k)*8
				s.Horiz[m][k] = [2]int32{i32(o), i32(o + 4)}
			}
		}
		s.HasHoriz = true
	}
	if u32(offHDMagic) == hdelayMagic {
		for m := range 2 {
			for k := range HorizTimebases {
				s.HDelay[m][k] = i32(offHDelay + (m*HorizTimebases+k)*4)
			}
		}
		s.FPGAID = p[offFPGAID]
		s.HasHDelay = true
	}
	if guard(guardSerial) {
		s.Serial = printable(p[offSerial : offSerial+18])
	}
	if u32(offBWGuard) == 0x18 && byteSum(p[offBWGuard:offBWCode+16])+u32(offBWSum) == 0 {
		s.BWCode = printable(p[offBWCode : offBWCode+16])
	}
	return s
}

// unitTrims is a trim table of ones: no digital gain correction.
// TRLC-LINKS: REQ-BRD-002
func unitTrims() (t [2][numVdiv]float64) {
	for ch := range t {
		for vd := range t[ch] {
			t[ch][vd] = 1
		}
	}
	return t
}

// printable is b up to its first NUL, "" when any byte before it is not
// printable ASCII.
// TRLC-LINKS: REQ-BRD-002
func printable(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	for _, c := range []byte(s) {
		if c < 0x20 || c > 0x7e {
			return ""
		}
	}
	return s
}

// GainTrim is channel ch's digital gain trim at calibration slot vd (the
// analog range in use), 1 when the file has none: the factory FPGA
// multiplies the converter codes by it, so a reading's true volts are its
// nominal volts times the trim.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-006
func (t *Table) GainTrim(ch, vd int) float64 {
	if ch < 0 || ch > 1 || vd < 0 || vd >= numVdiv || t.Trim[ch][vd] == 0 {
		return 1
	}
	return t.Trim[ch][vd]
}
