// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/labeth/open-dso-core/dsp"
	"github.com/labeth/open-sds1000-board/cal"
)

// Detent is one V/div step of the vertical ladder (spec 06 §4.3). The 2 mV
// and 5 mV detents run the 10 mV analog range with ×5/×2 display zoom — the
// code→volts mapping stays on the analog range; the zoom is display-only.
// TRLC-LINKS: REQ-BRD-001
type Detent struct {
	VdivV float64 // requested (displayed) volts/div
	Gain  uint8   // fine-gain DAC code
	Atten bool    // relay bit2: coarse range (true = attenuated 500 mV–10 V)
	Zoom  int     // display magnification (1, 2 or 5)
}

// Detents is the 12-step ladder; index is the detent number.
var Detents = []Detent{
	{0.002, 146, false, 5},
	{0.005, 146, false, 2},
	{0.010, 146, false, 1},
	{0.020, 63, false, 1},
	{0.050, 25, false, 1},
	{0.100, 12, false, 1},
	{0.200, 6, false, 1},
	{0.500, 115, true, 1},
	{1.0, 57, true, 1},
	{2.0, 28, true, 1},
	{5.0, 11, true, 1},
	{10.0, 6, true, 1},
}

// BootDetent is the factory bring-up detent (1 V/div) both channels sit at.
const BootDetent = 8

// PlanVdiv resolves requested volts/div to a detent index (1e-6 rel tol).
// TRLC-LINKS: REQ-BRD-001
func PlanVdiv(v float64) (int, bool) {
	for i, d := range Detents {
		if math.Abs(d.VdivV-v) <= d.VdivV*1e-6 {
			return i, true
		}
	}
	return 0, false
}

// Vdiv is the electrical volts/div of a detent (the 10 mV range for
// the zoomed detents): volts per sample code = Vdiv/50 (spec 06 §7.1).
// TRLC-LINKS: REQ-BRD-001
func Vdiv(idx int) float64 {
	d := Detents[idx]
	return d.VdivV * float64(d.Zoom)
}

// Coupling modes. On this clone coupling is modelled in SOFTWARE (the display
// path), not driven on the relay: the relay's AC bit does block DC (spec 06 §6),
// but the calibration and the trigger mapping are made with the relay in DC,
// and its GND bit does not ground the input (the factory firmware grounds in its
// FPGA). So the relay stays DC; AC = software DC-removal, GND = a flat ground
// trace. See dsp.CoupleDisplay.
const (
	CplDC  = dsp.CoupleDC
	CplAC  = dsp.CoupleAC
	CplGND = dsp.CoupleGND
)

// channelByte builds a relay channel byte (spec 06 §4.2): bit0 BWL(1=off,
// full bandwidth), bit2 coarse range, bit3 DC, bit5 always 1, bit7 converter-input
// routing (0 on CH1, 1 on CH2: each channel to its own cores; spec 06 §3).
// Coupling is software (see the coupling modes), so the relay stays DC.
// TRLC-LINKS: REQ-BRD-001
func channelByte(idx int, ch2, bwl bool) uint8 {
	b := uint8(0x20 | 0x01 | 0x08) // bit5 | BWL off | bit3 DC
	if bwl {
		b &^= 0x01 // bit0 clear engages the 20 MHz limit
	}
	if Detents[idx].Atten {
		b |= 0x04
	}
	if ch2 {
		b |= 0x80
	}
	return b
}

// FrontEnd owns the SPI shadows. It is producer-direct (off the GPMC bus)
// and serializes itself; it never touches the acquisition engine — it stages
// the offset DAC through the injected hook so the code re-anchors to each
// detent's calibrated zero when V/div changes.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007, REQ-BRD-008, REQ-BRD-009, REQ-BRD-010
type FrontEnd struct {
	stageMu sync.Mutex // an offset's request read, its code made and staged as one (before mu)
	mu      sync.Mutex
	tr      Transport
	sleep   func(time.Duration)
	tab     *cal.Table
	idx     [2]int
	trigSrc int     // relay byte2 source nibble: 0=C1, 1=C2, 2=EXT
	bwl     [2]bool // 20 MHz bandwidth limit engaged (relay bit0 clear)
	off     [2]bool // the channel is off (hal.Channel.On); both are always recorded
	emitted bool    // seed-don't-emit: leave the inherited analog range alone
	dirty   bool    // a relay or gain write waits for Flush
	vdivDue [2]bool // a channel's detent changed since the last Flush
	offDue  [2]bool // its offset code is still the one for the detent before (StagedOffsetV)
	// quad is the one-channel mode on channel quadCh (SetQuad): both converter
	// paths sample it (500 MS/s on the DL+, 1 GS/s on the CML+);
	// quadDue: it changed since the last Flush.
	quad, quadDue bool
	quadCh        int
	mirrors       [2]bool // a path whose offset DAC holds the other channel's offset (stageOther)
	was           written // what the last Flush put on the hardware

	stage       func(ch int, code uint16)              // offset-DAC stager (engine.SetOffsetDAC)
	onOffV      func(ch int, offV float64)             // applied-offset-volts hook (engine trigger reference)
	onVdiv      func(ch int, vdivV, zero, cpv float64) // V/div change hook (engine trigger map + per-detent cal)
	onApply     func()                                 // every relay/gain write (the engine discards data captured across it)
	onCpl       func(ch, mode int)                     // coupling change hook (engine: software AC trigger level)
	offReqV     [2]float64                             // requested input-referred offset volts
	offSet      [2]bool                                // whether the user has set an offset
	offStaged   [2]bool                                // whether a code was staged: no longer the boot's
	probe       [2]float64                             // per-channel probe attenuation (display multiplier)
	cpl         [2]int                                 // per-channel coupling (CplDC/CplAC/CplGND)
	trigCal     [2][numDetents]TrigCal                 // per-channel, per-detent trigger DAC cal
	zeroTrimV   [2][numDetents]float64                 // open-input 0 V position per detent (ZeroTrim)
	userGain    [2][numDetents]float64                 // the user's gain factor per analog detent (0: none; SetUserCal)
	userOff     [2][numDetents]float64                 // the user's offset scale per detent at the factory gain (0: none)
	userCal     *UserCal                               // the user calibration applied
	userCalFile string                                 // its file's name, for CalSource
}

// written is what a relay and gain write put on the hardware.
type written struct {
	idx    [2]int
	bwl    [2]bool
	quad   bool
	quadCh int
}

// New seeds both channels' shadows to the boot detent WITHOUT emitting —
// the inherited analog state stays untouched until the first user change
// (spec 06 §4.4 startup rule; an unseeded emit collapses the other
// channel's gain). tab may be nil (→ compiled defaults).
// TRLC-LINKS: REQ-BRD-001
func New(tr Transport, sleep func(time.Duration), tab *cal.Table) *FrontEnd {
	if sleep == nil {
		sleep = time.Sleep
	}
	if tab == nil {
		tab = cal.Defaults()
	}
	f := &FrontEnd{tr: tr, sleep: sleep, tab: tab, idx: [2]int{BootDetent, BootDetent}, probe: [2]float64{1, 1}, was: written{idx: [2]int{BootDetent, BootDetent}}}
	for ch, c := range fileTrigCal(tab) {
		if c.CPV != 0 {
			for d := range numDetents {
				f.trigCal[ch][d] = c
			}
		}
	}
	return f
}

// MaxProbe is the highest probe attenuation factor taken.
const MaxProbe = 10000

// ProbeOK reports a probe attenuation factor every way to set one takes: the
// panel, the page, SCPI and a setup. The analog range is the BNC's, so a factor
// below 1 has no scale.
// TRLC-LINKS: REQ-BRD-009
func ProbeOK(x float64) bool { return x >= 1 && x <= MaxProbe }

// ProbeOK is the package's, for a setup's restore (settings.Analog).
// TRLC-LINKS: REQ-BRD-009
func (f *FrontEnd) ProbeOK(x float64) bool { return ProbeOK(x) }

// SetProbe sets a channel's probe attenuation factor (ProbeOK). It is a
// pure display/readout multiplier — the analog gain is untouched; every volts
// readout (measurements, cursors, CSV, trigger level, offset) scales by it so
// the numbers reflect the signal at the probe tip.
// TRLC-LINKS: REQ-BRD-009
func (f *FrontEnd) SetProbe(ch int, x float64) {
	if x < 1 {
		x = 1
	}
	f.mu.Lock()
	f.probe[ch&1] = x
	f.mu.Unlock()
}

// ProbeFactor returns a channel's probe attenuation (default 1).
// TRLC-LINKS: REQ-BRD-009
func (f *FrontEnd) ProbeFactor(ch int) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.probe[ch&1]; p >= 1 {
		return p
	}
	return 1
}

// SetCoupling records a channel's input coupling (CplDC/CplAC/CplGND). It never
// touches the relay — coupling is a pure display transform on this clone (see
// the Coupling constants and dsp.CoupleDisplay), so it is always safe and takes
// effect on the next served/rendered frame.
// TRLC-LINKS: REQ-BRD-008
func (f *FrontEnd) SetCoupling(ch, mode int) error {
	if mode < CplDC || mode > CplGND {
		return fmt.Errorf("analog: bad coupling ch=%d mode=%d", ch, mode)
	}
	f.mu.Lock()
	f.cpl[ch&1] = mode
	fn := f.onCpl
	f.mu.Unlock()
	if fn != nil {
		fn(ch&1, mode)
	}
	return nil
}

// OnCoupling wires the coupling-change hook (engine.SetChannelCoupling): AC is
// a software transform, so the trigger level of an AC-coupled source needs
// the engine's help. Called immediately with both channels' coupling.
// TRLC-LINKS: REQ-BRD-008
func (f *FrontEnd) OnCoupling(fn func(ch, mode int)) {
	f.mu.Lock()
	f.onCpl = fn
	cpl := f.cpl
	f.mu.Unlock()
	if fn != nil {
		fn(0, cpl[0])
		fn(1, cpl[1])
	}
}

// Coupling returns a channel's coupling mode (default CplDC).
// TRLC-LINKS: REQ-BRD-008
func (f *FrontEnd) Coupling(ch int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cpl[ch&1]
}

// OnOffset wires the offset-DAC stager (engine.SetOffsetDAC). Until set,
// SetOffset just records the requested volts.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) OnOffset(fn func(ch int, code uint16)) { f.stage = fn }

// OnOffsetV wires the applied-offset-volts hook (engine.SetChannelOffsetV) so
// the trigger discrimination level rides the same offset reference as the
// samples. Called immediately with both channels' current applied offset.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) OnOffsetV(fn func(ch int, offV float64)) {
	f.onOffV = fn
	if fn != nil {
		fn(0, f.appliedOffV(0))
		fn(1, f.appliedOffV(1))
	}
}

// appliedOffV is the input-referred offset volts currently applied to a channel
// (0 if the user has never set one — the boot offset is left inherited and the
// display treats it as 0, matching vertScales).
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) appliedOffV(ch int) float64 {
	f.mu.Lock()
	set, req := f.offSet[ch&1], f.offReqV[ch&1]
	f.mu.Unlock()
	if !set {
		return 0
	}
	return f.OffsetVolts(ch, f.OffsetCode(ch, req))
}

// OnVdiv wires a V/div-change hook (engine.SetChannelVdiv) so the trigger
// level maps to the right display code. Called immediately with the seeded
// detents so the engine starts consistent.
// TRLC-LINKS: REQ-BRD-010
func (f *FrontEnd) OnVdiv(fn func(ch int, vdivV, zero, cpv float64)) {
	f.onVdiv = fn
	if fn != nil {
		f.mu.Lock()
		i0, i1 := f.idx[0], f.idx[1]
		f.mu.Unlock()
		z0, c0 := f.TrigCalActive(0)
		z1, c1 := f.TrigCalActive(1)
		fn(0, Vdiv(i0), z0, c0) // codes are on the analog range (zoomed detents included)
		fn(1, Vdiv(i1), z1, c1)
	}
}

// SetOffsetV is SetOffset without its code: the setup's restore.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-004
func (f *FrontEnd) SetOffsetV(ch int, volts float64) { f.SetOffset(ch, volts) }

// SetOffset records a requested input-referred offset in volts, derives the
// DAC code against the CURRENT detent's calibrated zero, and stages it.
// Being volts-based, the offset survives a V/div change (SetVdiv re-anchors).
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) SetOffset(ch int, volts float64) uint16 {
	ch &= 1
	f.mu.Lock()
	f.offReqV[ch], f.offSet[ch] = f.reachLocked(ch, f.idx[ch], volts), true
	f.mu.Unlock()
	return f.stageOffset(ch)
}

// stageOffset stages the DAC code of channel ch's offset as it is asked for
// now, and returns it. In the one-channel mode the shown channel's goes to
// both paths; the other channel's own waits for the mode's end (Flush).
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-014
func (f *FrontEnd) stageOffset(ch int) uint16 {
	f.stageMu.Lock()
	defer f.stageMu.Unlock()
	f.mu.Lock()
	volts, quad, qch := f.offReqV[ch], f.quad, f.quadCh
	f.offStaged[ch] = f.offStaged[ch] || (f.stage != nil && (!quad || ch == qch))
	f.mu.Unlock()
	code := f.OffsetCode(ch, volts)
	if quad && ch != qch {
		return code
	}
	if f.stage != nil {
		f.stage(ch, code)
		if quad {
			f.stage(1-ch, f.mirrorCode(ch, volts))
		}
	}
	if f.onOffV != nil {
		f.onOffV(ch, f.OffsetVolts(ch, code)) // keep the trigger reference current
	}
	return code
}

// reachLocked is an offset of volts as far as channel ch's DAC gives it on
// detent vd: within the tier's range (offsetTierRangeV), which a user's slope
// steeper than the tier's shortens, as the code's excursion is clamped
// (offsetCode). f.mu held.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) reachLocked(ch, vd int, volts float64) float64 {
	limit := offsetTierRangeV(vd)
	if k := f.slopeLocked(ch, vd) / offsetSlope(vd); k > 1 {
		limit /= k
	}
	return math.Max(-limit, math.Min(limit, volts))
}

// OffsetReqV returns the last requested offset volts for a channel.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) OffsetReqV(ch int) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.offReqV[ch&1]
}

// CalSource reports what calibration is loaded: file | backup | defaults,
// with " + " and the user calibration's file name while one applies over it.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) CalSource() string {
	f.mu.Lock()
	user, file := f.userCal != nil, f.userCalFile
	f.mu.Unlock()
	if user {
		return f.tab.Source + " + " + file
	}
	return f.tab.Source
}

// gainFor picks the per-unit gain-DAC code when a real cal file is loaded;
// the compiled-default case keeps the spec 06 ladder codes (validated on
// this hardware) rather than the firmware boot ladder.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) gainFor(ch, idx int) uint8 {
	idx = analogDetent(idx)
	if f.tab.Source != "defaults" {
		return uint8(f.tab.Rec[ch&1][idx].GainDAC) //nolint:gosec // G115: the gain DAC is 8-bit; the calibration keeps its codes (0..255) in an int16 field
	}
	return Detents[idx].Gain
}

// offsetZeroAndDetent returns the channel's current detent index and its
// calibrated 0 V offset-DAC code (per-(ch,vd) cal record; fallback boot
// default 10223), moved by the detent's zero trim: an open input reading
// +trim volts needs the zero slope·trim codes higher to sit at 0 V. f.tab is
// immutable after New.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) offsetZeroAndDetent(ch int) (int, float64) {
	vd, zero, _ := f.offsetLaw(ch)
	return vd, zero
}

// offsetLaw is channel ch's current detent, its 0 V offset-DAC code (as
// offsetZeroAndDetent) and its offset slope, codes per input volt: the
// tier's, times the user's offset scale there (SetUserCal).
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
func (f *FrontEnd) offsetLaw(ch int) (vd int, zero, slope float64) {
	f.mu.Lock()
	vd = f.idx[ch&1]
	trim := f.zeroTrimV[ch&1][vd]
	slope = f.slopeLocked(ch, vd)
	f.mu.Unlock()
	return vd, float64(f.tab.Rec[ch&1][analogDetent(vd)].Zero) + slope*trim, slope
}

// slopeLocked is channel ch's offset slope at detent vd: the tier's times
// the user's scale, which is kept at the factory gain and so divided by the
// user's gain factor in force (f.mu held).
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
func (f *FrontEnd) slopeLocked(ch, vd int) float64 {
	k := offsetSlope(vd)
	if vd >= 0 && vd < numDetents {
		if s := f.userOff[ch&1][vd]; s > 0 {
			k *= s / f.userGainLocked(ch, vd)
		}
	}
	return k
}

// GainTrim is channel ch's digital gain trim from the calibration file
// (spec 10 §4.3) at volts/div vdiv at the BNC: the factory FPGA multiplies
// the converter codes by it, which the open FPGA does not, so a reading's
// true volts are its nominal volts times the trim. The zoomed detents run
// the 10 mV range and take its trim. 1 at a V/div off the ladder or when
// the file has none.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-006
func (f *FrontEnd) GainTrim(ch int, vdiv float64) float64 {
	idx, ok := PlanVdiv(vdiv)
	if !ok {
		return 1
	}
	return f.gainTrim(ch, idx)
}

// analogDetent is the detent whose analog state a detent runs: the 2 and
// 5 mV/div zooms run the 10 mV range (spec 06 §4.4), so they take its cal
// record too. The cal file's own 2/5 mV records carry gain codes 219/164,
// which drive the analog gain about 5.5×/2× above the 10 mV range under a
// display that also zooms ×5/×2 (seen in an open-input zero sweep).
// TRLC-LINKS: REQ-BRD-001
func analogDetent(idx int) int {
	if idx >= 0 && idx < len(Detents) && Detents[idx].Zoom > 1 {
		for i, d := range Detents {
			if d.Zoom == 1 && !d.Atten {
				return i
			}
		}
	}
	return idx
}

// OffsetCode converts an input-referred offset in volts to a DAC code using the
// per-tier calibrated zero and the vendor per-division law (spec 06 §5.2):
// code = clamp(round(zero + 100·V)). Positive DAC changes raise the trace;
// the coarse attenuator sets the range clamp, not the codes-per-volt slope.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) OffsetCode(ch int, volts float64) uint16 {
	vd, zero, slope := f.offsetLaw(ch)
	return offsetCode(zero, vd, slope, volts)
}

// OffsetVolts is the inverse for labels/readback (spec 06 §5.2):
// V = (zero − code)/offsetSlope(tier), honest against the code OffsetCode made.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) OffsetVolts(ch int, code uint16) float64 {
	_, zero, slope := f.offsetLaw(ch)
	return (zero - float64(code)) / slope
}

// OffsetK returns the offset-DAC slope, codes per input-volt (spec 06 §5.2) —
// a FIXED constant (offsetCodesPerVolt), NOT scaled by V/div. The panel offset
// knob divides its fixed 20-code step by this (0.2 V/step attenuated, about
// 4 mV/step on the sensitive tier).
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) OffsetK(ch int) float64 {
	_, _, slope := f.offsetLaw(ch)
	return slope
}

// DCVolts is the calibrated detent-invariant DC diagnostic (spec 10 §3.3).
// TRLC-LINKS: REQ-BRD-006
func (f *FrontEnd) DCVolts(ch int, meanCode float64) float64 {
	f.mu.Lock()
	vd := f.idx[ch&1]
	f.mu.Unlock()
	return f.tab.DCVolts(ch&1, analogDetent(vd), meanCode)
}

// TRLC-LINKS: REQ-BRD-001, REQ-BRD-014
func (f *FrontEnd) relayWord() uint32 {
	idx, bwl := f.pathDetents()
	b0 := channelByte(idx[0], false, bwl[0])
	b1 := channelByte(idx[1], true, bwl[1])
	if f.quad {
		// spec 06 section 5: C1's mode sets C1's bit 7, C2's clears C2's
		if f.quadCh == 0 {
			b0 |= 0x80
		} else {
			b1 &^= 0x80
		}
	}
	b2 := uint8((0x70 | (f.trigSrc&3)<<2) & 0xff) // DC trigger-coupling nibble
	return uint32(b0) | uint32(b1)<<8 | uint32(b2)<<16
}

// pathDetents is the detent and bandwidth limit each channel's converter
// path is set to: its own, but in the one-channel mode the other path takes
// the one channel's, as its converters sample that channel. Caller holds
// f.mu.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-014
func (f *FrontEnd) pathDetents() (idx [2]int, bwl [2]bool) {
	idx, bwl = f.idx, f.bwl
	if f.quad {
		c := f.quadCh & 1
		idx[1-c], bwl[1-c] = f.idx[c], f.bwl[c]
	}
	return idx, bwl
}

// SetQuad sets the one-channel mode (DL+ spec 03 section 1, CML+ spec 04
// section 4.1) on channel ch, or off: the relay word routes ch to the other
// channel's converters (DL+ spec 06 section 5, CML+ spec 06 section 3),
// whose path then takes ch's detent, bandwidth limit,
// gain and input-referred offset. A change goes to the hardware at the
// owner's next Flush, which re-stages the other channel's offset.
// TRLC-LINKS: REQ-BRD-014
func (f *FrontEnd) SetQuad(on bool, ch int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch &= 1
	if on == f.quad && (!on || ch == f.quadCh) {
		return
	}
	f.quad, f.quadCh = on, ch
	f.dirty, f.quadDue, f.emitted = true, true, true
}

// Quad reports the one-channel mode and its channel.
// TRLC-LINKS: REQ-BRD-014
func (f *FrontEnd) Quad() (on bool, ch int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.quad, f.quadCh
}

// mirrorCode is the other channel's offset DAC code that puts its path at
// channel c's detent and offset volts: its own calibrated zero at c's
// detent.
// TRLC-LINKS: REQ-BRD-014, REQ-BRD-007
func (f *FrontEnd) mirrorCode(c int, volts float64) uint16 {
	o := 1 - c&1
	f.mu.Lock()
	vd := f.idx[c&1]
	trim := f.zeroTrimV[o][vd]
	slope := f.slopeLocked(o, vd)
	f.mu.Unlock()
	return offsetCode(float64(f.tab.Rec[o][analogDetent(vd)].Zero)+slope*trim, vd, slope, volts)
}

// stageOther stages, in the one-channel mode on channel c, the other
// channel's offset DAC as the mirror of c's requested volts req[c].
// TRLC-LINKS: REQ-BRD-014, REQ-BRD-007
func (f *FrontEnd) stageOther(c int) {
	f.stageMu.Lock()
	defer f.stageMu.Unlock()
	if f.stage != nil {
		f.stage(1-c&1, f.mirrorCode(c, f.OffsetReqV(c)))
	}
}

// apply emits the exact spec 06 §4.4 sequence: the FULL absolute relay word
// (never read-modify-write), a ~400 µs relay settle, then BOTH gain bytes,
// CH2 first. Caller holds f.mu.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) applyLocked() error {
	if err := f.tr.WriteRelay(f.relayWord()); err != nil {
		return err
	}
	f.sleep(400 * time.Microsecond)
	idx, _ := f.pathDetents()
	if err := f.tr.WriteGain(f.gainFor(1, idx[1]), f.gainFor(0, idx[0])); err != nil {
		return err
	}
	if f.onApply != nil {
		f.onApply()
	}
	return nil
}

// OnApply wires a hook run after every relay and gain write (V/div, BWL,
// coupling), changed or not: relays switching disturb the input briefly.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) OnApply(fn func()) {
	f.mu.Lock()
	f.onApply = fn
	f.mu.Unlock()
}

// SetBWL engages or releases a channel's 20 MHz bandwidth-limit relay at
// the owner's next Flush. The firmware re-applies the gain ladder after a
// BWL change (spec 06 §6), so the whole relay word and both gain bytes are
// re-emitted.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) SetBWL(ch int, on bool) error {
	if ch < 0 || ch > 1 {
		return fmt.Errorf("analog: bad channel %d", ch)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bwl[ch] = on
	f.dirty, f.emitted = true, true
	return nil
}

// BWL reports whether a channel's bandwidth limit is engaged.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) BWL(ch int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bwl[ch&1]
}

// ChannelState is a channel's requested offset, coupling, probe factor and
// bandwidth limit under one lock (a saved setup reads them all).
// TRLC-LINKS: REQ-BRD-005
func (f *FrontEnd) ChannelState(ch int) (offV float64, cpl int, probe float64, bwl bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	probe = f.probe[ch&1]
	if probe < 1 {
		probe = 1
	}
	return f.offReqV[ch&1], f.cpl[ch&1], probe, f.bwl[ch&1]
}

// SetVdiv sets a channel's detent (0=C1, 1=C2). The relay and gain words
// go to the hardware at the owner's next Flush; then the engine's trigger
// map hears the new range and the offset DAC code is re-derived against
// the new detent's calibrated zero and re-staged (the input-referred offset
// must survive a range change). An offset the new detent's tier does not reach
// is taken to its end here, so that the state says what the DAC will give.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func (f *FrontEnd) SetVdiv(ch, idx int) error {
	if ch < 0 || ch > 1 || idx < 0 || idx >= len(Detents) {
		return fmt.Errorf("analog: bad vdiv ch=%d idx=%d", ch, idx)
	}
	f.mu.Lock()
	f.idx[ch] = idx
	f.offReqV[ch] = f.reachLocked(ch, idx, f.offReqV[ch])
	f.dirty, f.vdivDue[ch], f.offDue[ch], f.emitted = true, true, true, true
	f.mu.Unlock()
	return nil
}

// Pending reports that a relay or gain write waits for Flush.
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) Pending() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dirty
}

// Flush writes what the setters left for the hardware, on the acquisition
// owner while no capture is armed: the whole relay word, the ~400 µs relay
// settle and both gain bytes (apply), then, for each channel whose detent
// changed, the engine's trigger map and its offset DAC code on the new
// detent. wrote is false when nothing was due.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func (f *FrontEnd) Flush() (wrote bool, err error) {
	f.mu.Lock()
	if !f.dirty {
		f.mu.Unlock()
		return false, nil
	}
	f.dirty = false
	due := f.vdivDue
	f.vdivDue = [2]bool{}
	idx := f.idx
	quad, qch, quadDue := f.quad, f.quadCh, f.quadDue
	f.quadDue = false
	was := f.mirrors // which path held the other's offset
	f.mirrors = [2]bool{}
	if quad {
		f.mirrors[1-qch] = true
	}
	offDue := f.offDue
	for ch := range was { // the other's code until vdivApplied
		f.offDue[ch] = f.offDue[ch] || (was[ch] && !f.mirrors[ch])
	}
	if err = f.applyLocked(); err != nil {
		// Not on the hardware: due again, with the offsets that follow it.
		f.dirty, f.quadDue, f.mirrors, f.offDue = true, quadDue, was, offDue
		f.vdivDue = due
		f.mu.Unlock()
		return true, err
	}
	f.was = written{idx: f.idx, bwl: f.bwl, quad: f.quad, quadCh: f.quadCh}
	f.mu.Unlock()
	for ch := range due {
		if due[ch] && (!quad || ch == qch) {
			f.vdivApplied(ch, idx[ch])
		}
	}
	// the other path follows the shown channel's detent and offset, and
	// takes its own back when the mode ends
	for ch := range was {
		if was[ch] && !due[ch] && (!quad || ch == qch) {
			f.vdivApplied(ch, idx[ch])
		}
	}
	if quad && quadDue {
		f.stageOther(qch)
	}
	return true, nil
}

// Revert gives up what Flush could not write: the detents, the bandwidth limits
// and the one-channel mode are those the hardware has again, and nothing is due.
// changed reports a V/div or a bandwidth limit asked for and not had. The relays
// may have taken a word whose gains failed, so they are written once more,
// whether they answer or not.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func (f *FrontEnd) Revert() (changed bool) {
	f.mu.Lock()
	if !f.dirty {
		f.mu.Unlock()
		return false
	}
	changed = f.idx != f.was.idx || f.bwl != f.was.bwl
	f.idx, f.bwl, f.quad, f.quadCh = f.was.idx, f.was.bwl, f.was.quad, f.was.quadCh
	due := f.vdivDue
	f.dirty, f.quadDue, f.vdivDue = false, false, [2]bool{}
	for ch := range due {
		if due[ch] {
			f.offReqV[ch] = f.reachLocked(ch, f.idx[ch], f.offReqV[ch])
		}
	}
	_ = f.applyLocked()
	idx, quad, qch := f.idx, f.quad, f.quadCh
	f.mu.Unlock()
	for ch := range due {
		if due[ch] && (!quad || ch == qch) { // an offset set since was worked out on the detent given up
			f.vdivApplied(ch, idx[ch])
		}
	}
	return changed
}

// vdivApplied tells the engine of channel ch's applied detent idx and
// re-stages its offset, as asked for now, on it.
// TRLC-LINKS: REQ-BRD-001, REQ-BRD-007
func (f *FrontEnd) vdivApplied(ch, idx int) {
	if f.onVdiv != nil {
		z, c := f.TrigCalActive(ch)
		f.onVdiv(ch, Vdiv(idx), z, c) // codes are on the analog range: keep the engine's trigger map current
	}
	// Re-stage even when no offset was ever set: each detent has its own
	// zero, and the sensitive tier's slope is 48× the attenuated one, so the
	// previous detent's code leaves the trace off centre.
	if f.stage != nil {
		f.stageOffset(ch)
	}
	f.mu.Lock()
	f.offDue[ch] = f.vdivDue[ch] // another detent was asked for meanwhile
	f.mu.Unlock()
}

// StagedOffsetV is OffsetVolts of the code staged for channel ch. From a V/div
// change to its Flush that is the detent before's, whose zero is another: the
// offset is then what the code for the new detent will give, not the old code
// read on it (0.26 V off from 5 V to 500 mV a division). A path that mirrors the
// shown channel's offset (stageOther) holds that one's code, on that one's scale:
// its own offset is the one asked for.
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) StagedOffsetV(ch int, code uint16) float64 {
	f.mu.Lock()
	due, req := f.offDue[ch&1] || f.mirrors[ch&1], f.offReqV[ch&1]
	f.mu.Unlock()
	if due {
		code = f.OffsetCode(ch, req)
	}
	return f.OffsetVolts(ch, code)
}

// Snapshot returns the detent indices and whether the shadows were ever
// emitted (false = the instrument still runs the inherited boot range).
// TRLC-LINKS: REQ-BRD-001
func (f *FrontEnd) Snapshot() (idx [2]int, emitted bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.idx, f.emitted
}

// ---- vertical offset DAC value mapping (spec 06 §5.2 / spec 10 §7.4) ----
//
// The offset DAC is a CS3 (GPMC) register flushed by the engine owner; this is
// only the volts↔code math. The DAC injects a level shift AHEAD of the fine gain
// stage, so the offset is INPUT-REFERRED with a FIXED slope in volts — it does
// NOT scale by V/div. The per-range analog gain already scales the trace with
// V/div; scaling the code by V/div as well double-counts it.
//
//	code = clamp( round( zero − offsetSlope(tier)·V ) )
//
// Positive offset lowers the DAC code and raises the displayed trace (0 V →
// zero): raising the code raises the converters' raw codes, and the FPGA inverts
// the raw codes so rising input volts read as rising codes. The coarse attenuator
// (Detents[idx].Atten) sets only the per-tier ±range clamp, not the slope.
// The sensitive ×1 ranges (≤200 mV/div) need their own, much steeper slope
// (offsetSlope); with the attenuated slope they looked bench-dead.

// offsetCodesPerVolt is the offset DAC slope in DAC codes per INPUT-VOLT (FIXED,
// not per-division). BENCH-MEASURED = 100: at 1 V/div a −1.6 V offset (160 codes)
// moves the trace 1.6 div (1:1), and the SAME 160 codes gives the correct 0.8 div
// at 2 V/div and 3.2 div at 500 mV/div (the gain scales it). The RE passes' scaled
// `100·(V/VDIV)` form is WRONG — it moved the trace 0.5×/1×/2× across 2 V/1 V/
// 500 mV (double-counting the gain's 1/VDIV). A corrected RE pass may re-pin this.
const offsetCodesPerVolt = 100.0

// offsetCodesPerVoltSensitive is the same DAC's slope on the sensitive tier
// (≤200 mV/div, attenuator out), where it reaches the input about 48× more
// weakly. Measured on CH1 with a quiet input: 4350–5340
// codes/V across 10–200 mV/div (scatter is ADC resolution); 4800 is used for
// the whole tier. With 100 there, an offset moved the trace 1/48 as far as
// asked — the "bench-dead" sensitive-tier offset.
const offsetCodesPerVoltSensitive = 4800.0

// offsetSlope is the offset DAC slope, codes per input volt, for a detent's tier.
// TRLC-LINKS: REQ-BRD-007
func offsetSlope(idx int) float64 {
	if idx >= 0 && idx < len(Detents) && Detents[idx].Atten {
		return offsetCodesPerVolt
	}
	return offsetCodesPerVoltSensitive
}

// offsetTierRangeV is the nominal input-referred offset range for the detent's
// tier, set by the coarse attenuator (spec 06 §5.2.1 / datasheet): ±1.6 V on the
// sensitive ×1 tier, ±40 V on the attenuated ×25 tier. (The ×1 tier is nominal —
// the offset DAC is bench-dead there.)
// TRLC-LINKS: REQ-BRD-007
func offsetTierRangeV(idx int) float64 {
	if idx >= 0 && idx < len(Detents) && Detents[idx].Atten {
		return 40.0
	}
	return 1.6
}

// offsetCode is the offset law (spec 06 §5.2): the excursion is slope·V DAC
// codes (the tier's, or the user's measured scale of it), clamped to the per-tier
// ±range about zero, then the final 16-bit rail [0, 0xFFFF].
// TRLC-LINKS: REQ-BRD-007
func offsetCode(zero float64, vd int, slope, volts float64) uint16 {
	code := math.Round(zero - slope*volts)
	clamp := offsetSlope(vd) * offsetTierRangeV(vd)
	if lo := zero - clamp; code < lo {
		code = lo
	}
	if hi := zero + clamp; code > hi {
		code = hi
	}
	if code < 0 {
		code = 0
	}
	if code > 0xFFFF {
		code = 0xFFFF
	}
	return uint16(code)
}

// offsetZeroFallback is the boot-default 0 V code (0x27ef, spec 10 §4). The
// table-less fallbacks have no detent context, so they assume the boot detent
// (1 V/div, idx 8, attenuated tier).
const offsetZeroFallback = 10223

// OffsetCode is the table-less fallback mapping (front end unavailable): the
// boot detent's 1 V/div slope and ×25 tier clamp about the boot-default zero.
// TRLC-LINKS: REQ-BRD-007
func OffsetCode(_ int, volts float64) uint16 {
	return offsetCode(offsetZeroFallback, BootDetent, offsetSlope(BootDetent), volts)
}

// OffsetVolts is the fallback inverse for labels/readback.
// TRLC-LINKS: REQ-BRD-007
func OffsetVolts(_ int, code uint16) float64 {
	return (offsetZeroFallback - float64(code)) / offsetSlope(BootDetent)
}
