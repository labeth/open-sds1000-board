// Package cal loads the per-unit factory calibration (spec 10): the
// scrambled 2752-byte blob at firmdata0/calibration.dat. The factory app's
// in-RAM table does not exist under a clean takeover — the app builds its
// own table from the file, falling back to the redundant backup and then to
// compiled defaults ("Calibration memory lost").
// ENGMODEL-OWNER-UNIT: FU-BRD-CAL
package cal

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
)

const (
	fileSize    = 2752  // 0xac0
	payloadSize = 0xabc // 2748
	numVdiv     = 12    // cal slots vd 0..11 per channel
)

// Rec is one per-(channel, V/div) calibration record (Block A).
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-006
type Rec struct {
	GainDAC int16   // fine analog gain code (spidev1.1)
	Zero    int16   // offset-DAC zero (live-zero; file +2 copies to both)
	Gain    float32 // per-decade coefficient — DC-volts diagnostic ONLY,
	// never a render gain (GAIN/Vdiv cancels across detents)
}

// Table is the in-process calibration table.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-006
type Table struct {
	Rec [2][numVdiv]Rec
	// Sections is the rest of the file: what it carries past Block A.
	Sections
	Source string // "file" | "backup" | "defaults"
}

// Default paths on the device.
const (
	PathPrimary = "/usr/bin/siglent/firmdata0/calibration.dat"
	PathBackup  = "/usr/bin/siglent/firmdata0/calibration_bak.dat"
)

// Load reads the cal chain: primary → backup → compiled defaults. It never
// fails; check Source to see what was loaded.
// TRLC-LINKS: REQ-BRD-002
func Load(logf func(string, ...any)) *Table {
	t, err := LoadFile(PathPrimary)
	if err == nil {
		t.Source = "file"
		logf("cal: loaded %s", PathPrimary)
		return t
	}
	logf("cal: %s: %v", PathPrimary, err)
	t, err = LoadFile(PathBackup)
	if err == nil {
		t.Source = "backup"
		logf("cal: loaded backup %s", PathBackup)
		return t
	}
	logf("cal: %s: %v", PathBackup, err)
	logf("cal: CALIBRATION MEMORY LOST — using compiled defaults")
	return Defaults()
}

// LoadFile parses one calibration blob.
// TRLC-LINKS: REQ-BRD-002
func LoadFile(path string) (*Table, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the path is the firmware's calibration file or a test's, never a client's
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

// Parse validates, de-scrambles and parses a raw 2752-byte blob.
// TRLC-LINKS: REQ-BRD-002
func Parse(raw []byte) (*Table, error) {
	if len(raw) != fileSize {
		return nil, fmt.Errorf("cal: size %d, want %d", len(raw), fileSize)
	}
	// Acceptance is the word-0 checksum: (sum(payload) + word0) ≡ 0. Block A's
	// section guard is not checked; a unit's own file always carries it.
	word0 := binary.LittleEndian.Uint32(raw[0:4])
	if sum := byteSum(raw[4:]); sum+word0 != 0 {
		return nil, fmt.Errorf("cal: checksum mismatch (sum=%#x word0=%#x)", sum, word0)
	}

	// The first two steps of descramble (reverse, then NOT the back half)
	// as the copy is made, one pass in place of three.
	payload := make([]byte, payloadSize)
	src := raw[4:]
	back := payloadSize - payloadSize/2
	for i := range payload {
		b := src[payloadSize-1-i]
		if i >= back {
			b = ^b
		}
		payload[i] = b
	}
	notTriangular(payload)

	t := &Table{Sections: parseSections(payload)}
	for ch := range 2 {
		for vd := range numVdiv {
			base := (ch*numVdiv + vd) * 8
			t.Rec[ch][vd] = Rec{
				GainDAC: int16(binary.LittleEndian.Uint16(payload[base:])),   //nolint:gosec // G115: the word is a two's-complement int16 on disk
				Zero:    int16(binary.LittleEndian.Uint16(payload[base+2:])), //nolint:gosec // G115: the word is a two's-complement int16 on disk
				Gain:    math.Float32frombits(binary.LittleEndian.Uint32(payload[base+4:])),
			}
		}
	}
	return t, nil
}

// TRLC-LINKS: REQ-BRD-002
func notTriangular(buf []byte) {
	pos, step := 1, 2
	for pos < len(buf) {
		buf[pos] = ^buf[pos]
		pos += step
		step++
	}
}

// byteSum is the sum of b's bytes, eight at a time: the bytes of a word
// summed into four 16-bit lanes, folded before a lane can overflow.
// TRLC-LINKS: REQ-BRD-002
func byteSum(b []byte) uint32 {
	const lo = 0x00ff00ff00ff00ff
	var sum uint64
	for len(b) >= 8 {
		var lanes uint64
		n := min(len(b)/8, 128) // 128 words of at most 2*255 a lane fit 16 bits
		for k := range n {
			w := binary.LittleEndian.Uint64(b[8*k:])
			lanes += w&lo + w>>8&lo
		}
		b = b[8*n:]
		sum += lanes&0xffff + lanes>>16&0xffff + lanes>>32&0xffff + lanes>>48
	}
	for _, v := range b {
		sum += uint64(v)
	}
	return uint32(sum)
}

// Defaults is the compiled fallback table (firmware boot-default ladder).
// Working but uncalibrated; offset zeros at the boot default 10223 (0x27ef).
// TRLC-LINKS: REQ-BRD-002
func Defaults() *Table {
	gainDAC := [numVdiv]int16{0xe6, 0xa8, 0x94, 0x5e, 0x45, 0x20, 0x10, 0x08, 0x0d, 0x1c, 0x48, 0x05}
	// NOTE the per-range break at index 4→5 (0.936 → 16.495): never
	// interpolate this ladder monotonically.
	gain := [numVdiv]float32{19.190, 8.845, 3.801, 1.841, 0.936, 16.495, 8.547, 4.206, 1.719, 0.902, 0.426, 0.169}
	t := &Table{Source: "defaults", Sections: Sections{Trim: unitTrims()}}
	for ch := range 2 {
		for vd := range numVdiv {
			t.Rec[ch][vd] = Rec{GainDAC: gainDAC[vd], Zero: 0x27ef, Gain: gain[vd]}
		}
	}
	return t
}

// DCVolts is the detent-invariant DC diagnostic (spec 10 §3.3):
// (mean − 128) · GAIN / 110. The GAIN coefficient's only consumer.
// TRLC-LINKS: REQ-BRD-006
func (t *Table) DCVolts(ch, vd int, meanCode float64) float64 {
	if ch < 0 || ch > 1 || vd < 0 || vd >= numVdiv {
		return 0
	}
	return (meanCode - 128) * float64(t.Rec[ch][vd].Gain) / 110.0
}
