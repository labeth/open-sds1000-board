// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"math"

	"github.com/labeth/open-sds1000-board/cal"
)

// Trigger-level calibration.
//
// The trigger comparator threshold is referred to the DISPLAYED signal: the
// threshold DAC is compared to the post-gain (post-PGA) trace, so a fixed DAC
// code corresponds to a fixed number of DISPLAY volts regardless of the V/div
// detent. Clean bench characterization (FPGA DAC driving a triangle whose
// amplitude is shaped per detent so it sits on-screen and non-railed; the
// firing-band CENTRE regressed against the calibrated Vmean, which is immune to
// edge-rounding bias) proved this directly: across 0.05–1.0 V/div (a 20× span,
// both the ×1 and ×25 attenuator tiers) the codes-per-DISPLAY-volt slope is
// CONSTANT (911 ± ~10) and the 0 V code is constant (31437 ± ~15). See
// docs/trigcal-notes.md. So the cal is a single GLOBAL {Zero, CPV}, NOT a
// per-detent table — the earlier "codes/div ~1056, slope ∝ 1/Vdiv" theory
// was a measurement artifact (rounded sine peaks + offset-DAC contamination in
// the old offset-slope method). The per-(channel, detent) storage below holds
// each channel's cal from the unit's calibration file (fileTrigCal); a
// channel without one resolves to globalFit.

// numDetents is the V/div ladder length (len(Detents)); a fixed array keeps the
// cal cheap to copy and index.
const numDetents = 12

// TrigCal is one detent's trigger-DAC calibration: code = Zero − CPV·V, where V
// is input-referred volts at the BNC (before the probe multiplier). Zero is the
// DAC code for 0 V; CPV is DAC codes per input-volt.
// TRLC-LINKS: REQ-BRD-010
type TrigCal struct {
	Zero float64 `json:"zero"`
	CPV  float64 `json:"cpv"`
}

// globalFit is the measured global trigger cal: code = 31437 − 911·V (BNC volts,
// probe not folded). Established by clean FPGA-DAC characterization on the
// reference unit (docs/trigcal-notes.md): a per-detent regression of firing-band
// centre vs Vmean across 0.05–1.0 V/div gives CPV = 911.3 codes/display-volt and
// Zero = 31437, constant across the whole ladder. This cuts the worst-case
// WYSIWYG level error from 0.041 V (old 938/31434 fit) to 0.012 V. Because the
// slope is genuinely constant, this single value is correct at every detent.
var globalFit = TrigCal{Zero: 31437, CPV: 911}

// defaultTrigCal is the per-detent override table. It is EMPTY: the measured cal
// is a single global constant (globalFit), so no per-detent values are needed.
// The per-unit cal is each channel's from its calibration file (fileTrigCal),
// installed by New; SetTrigCalDetent overrides a detent.
var defaultTrigCal [numDetents]TrigCal

// The calibration file's Block B (spec 10 §3.1) is the factory app's
// trigger-level calibration: code = zero + level·gain/scale. Against this
// comparator, measured on the reference unit (docs/trigcal-notes.md and a
// threshold sweep at 50 mV–500 mV/div on both channels), its gain holds
// the unit's slope as 25·gain codes a volt (the reference unit's file
// gives 912.9, the measured fit 911), and its zero sits a fixed
// vendorZeroShift above the comparator's own 0 V code. Each channel's
// file cal is the mean over the analog ranges, as the comparator's 0 V code
// and slope do not follow the detent; one the file puts beyond
// fileTrigLimit of the measured fit is not taken.
const (
	vendorZeroShift = 439.4 // the reference unit's Block B mean zero (both channels) − its measured 0 V code
	codesPerDivTrig = 25    // the factory app's level scale: its gain is in codes a 1/25 volt
)

// fileTrigLimit is how far a file's trigger cal may sit from globalFit:
// beyond it the file is not this comparator's and the fit stays.
var fileTrigLimit = TrigCal{Zero: 100, CPV: 0.08 * globalFit.CPV}

// fileTrigCal is each channel's trigger cal from tab's Block B (zero CPV:
// none, the global fit stays).
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-010
func fileTrigCal(tab *cal.Table) (out [2]TrigCal) {
	if tab == nil || !tab.HasTrig {
		return out
	}
	for ch := range 2 {
		var zero, gain float64
		n := 0
		for d, det := range Detents {
			if det.Zoom != 1 || d >= len(tab.Trig[ch]) {
				continue
			}
			zero += float64(tab.Trig[ch][d].Zero)
			gain += float64(tab.Trig[ch][d].Gain)
			n++
		}
		if n == 0 {
			continue
		}
		c := TrigCal{Zero: zero/float64(n) - vendorZeroShift, CPV: codesPerDivTrig * gain / float64(n)}
		if math.Abs(c.Zero-globalFit.Zero) > fileTrigLimit.Zero || math.Abs(c.CPV-globalFit.CPV) > fileTrigLimit.CPV {
			continue
		}
		out[ch] = c
	}
	return out
}

// calFor returns the source channel's active cal for its current detent: a
// per-unit override if installed, else the nominal per-detent default, else the
// global fit. Caller holds f.mu.
// TRLC-LINKS: REQ-BRD-010
func (f *FrontEnd) calFor(srcCh int) TrigCal {
	i := f.idx[srcCh&1]
	if c := f.trigCal[srcCh&1][i]; c.CPV != 0 {
		return c
	}
	if c := defaultTrigCal[i]; c.CPV != 0 {
		return c
	}
	return globalFit
}

// TrigVolts converts a trigger DAC code to probe-tip input volts at the source
// channel's current detent. Matches the historical `TrigLevelVolts(code)·probe`
// when the cal is the default fit.
// TRLC-LINKS: REQ-BRD-010
func (f *FrontEnd) TrigVolts(code uint16, srcCh int) float64 {
	f.mu.Lock()
	c, probe := f.calFor(srcCh), f.probe[srcCh&1]
	f.mu.Unlock()
	return (c.Zero - float64(code)) / c.CPV * probe
}

// TrigCode converts probe-tip input volts to a trigger DAC code (unclamped —
// the engine clamps to [TrigCodeMin,TrigCodeMax]).
// TRLC-LINKS: REQ-BRD-010
func (f *FrontEnd) TrigCode(volts float64, srcCh int) float64 {
	f.mu.Lock()
	c, probe := f.calFor(srcCh), f.probe[srcCh&1]
	f.mu.Unlock()
	return c.Zero - c.CPV*volts/probe
}

// TrigCalActive returns the source channel's active {Zero, CPV} (BNC-referred,
// probe NOT folded) — pushed to the engine's centring map and the browser so
// both convert with the same per-detent slope. Returns the raw cal so callers
// keep applying probe exactly as before.
// TRLC-LINKS: REQ-BRD-010
func (f *FrontEnd) TrigCalActive(srcCh int) (zero, cpv float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calFor(srcCh)
	return c.Zero, c.CPV
}

// SetTrigCalDetent installs one detent's cal for a channel (from the loader /
// characterization routine). A zero CPV clears it back to the default fit.
// TRLC-LINKS: REQ-BRD-010
func (f *FrontEnd) SetTrigCalDetent(ch, detent int, c TrigCal) {
	if detent < 0 || detent >= numDetents {
		return
	}
	f.mu.Lock()
	f.trigCal[ch&1][detent] = c
	f.mu.Unlock()
}
