// Package usercal is how a unit's owner calibrates it on top of the factory
// calibration (analog.UserCal): the zero measured at every V/div step with
// the inputs shorted to ground (each probe's tip on its ground clip), a channel's gain at its V/div step from a known
// DC voltage, a channel's magnitude response from a fast-edged square wave,
// and the file read, replaced or removed, as /api/usercal
// routes both scopes' web servers carry. The procedures drive the scope
// through its own public web API (the settings rows and the record), as a
// script would, so they take the same paths as everything else.
// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG
package usercal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labeth/open-dso-core/faults"
	"github.com/labeth/open-sds1000-board/analog"
)

// RawRecord is one channel's un-windowed record taken for response
// calibration: converter codes on the 0..255 scale (25 codes a division,
// mid-scale 128; fractional bits from Q8.8 precision words kept when
// present), the sample interval in seconds, whether the record was captured
// at the converters' full sample rate (not decimated, envelope or
// peak-detect), and the frame sequence number so the caller can ask for the
// next distinct capture.
// TRLC-LINKS: REQ-BRD-015
type RawRecord struct {
	Seq      uint64
	Samples  []float64
	SampleS  float64
	FullRate bool
}

// Scope is the scope as the procedures drive it.
type Scope interface {
	// Row is a settings row's text; SetRow sets it by text, SetValue by
	// number.
	Row(ctx context.Context, id string) (string, error)
	SetRow(ctx context.Context, id, text string) error
	SetValue(ctx context.Context, id string, v float64) error
	// Record is a record taken after the call: each channel's codes, volts
	// a code and offset volts (volts = (code-128)·vpc - off).
	Record(ctx context.Context) (codes [2][]uint8, vpc, off [2]float64, err error)
	// RawRecord is one un-windowed record of channel ch (0: CH1, 1: CH2)
	// taken after afterSeq (0: any available capture).
	RawRecord(ctx context.Context, ch int, afterSeq uint64) (RawRecord, error)
}

// Front is the front end whose calibration the procedures read.
type Front interface {
	ZeroTrimAt(ch int, vdiv float64) float64
	UserGainAt(ch int, vdiv float64) float64
	UserCal() *analog.UserCal
}

// Steps are the V/div steps the zero is measured at: the ladder.
var Steps = []float64{.002, .005, .01, .02, .05, .1, .2, .5, 1, 2, 5, 10}

// Settle is the wait after a V/div step before its records are read: the
// relays and the offset DAC settle, the frames of the step before drain.
var Settle = 1500 * time.Millisecond

// The rows a procedure changes, restored after it in this order: a probe
// factor scales the V/div and the offset, a V/div bounds the offset, and
// trigger type precedes trigger source/slope.
var touched = []string{
	"ch1.on", "ch2.on", "ch1.probe", "ch2.probe", "ch1.vdiv", "ch2.vdiv",
	"ch1.offset", "ch2.offset", "ch1.coupling", "ch2.coupling",
	"time.tdiv", "trig.type", "trig.edge", "trig.mode", "acq.mode",
}

// recordMean is each channel's mean volts in one record, and its codes'
// spread.
// TRLC-LINKS: REQ-BRD-015
func recordMean(ctx context.Context, sc Scope) (mean, spread [2]float64, err error) {
	codes, vpc, off, err := sc.Record(ctx)
	if err != nil {
		return mean, spread, err
	}
	for ch := range 2 {
		if len(codes[ch]) == 0 {
			return mean, spread, fmt.Errorf("input CH%d: the record holds no samples", ch+1)
		}
		var sum, sq float64
		for _, c := range codes[ch] {
			sum += float64(c)
			sq += float64(c) * float64(c)
		}
		n := float64(len(codes[ch]))
		m := sum / n
		mean[ch] = (m-128)*vpc[ch] - off[ch]
		spread[ch] = math.Sqrt(math.Max(0, sq/n-m*m))
	}
	return mean, spread, nil
}

// RetakeSpread is a record's codes spread past which it is read again (up
// to Retakes times): a rare record goes out without its converter cores'
// correction, its cores apart. A spread that stays is the input's.
var (
	RetakeSpread = 2.5
	Retakes      = 3
)

// steadyRecord is recordMean of a record whose spread stays under
// RetakeSpread on both channels, retaking up to Retakes times; past them
// the last record's.
// TRLC-LINKS: REQ-BRD-015
func steadyRecord(ctx context.Context, sc Scope) (mean, spread [2]float64, err error) {
	for try := 0; ; try++ {
		mean, spread, err = recordMean(ctx, sc)
		if err != nil || try >= Retakes || (spread[0] <= RetakeSpread && spread[1] <= RetakeSpread) {
			return mean, spread, err
		}
	}
}

// restore sets the rows back to saved; the first failure is returned.
// TRLC-LINKS: REQ-BRD-015
func restore(ctx context.Context, sc Scope, saved map[string]string) error {
	var first error
	for _, id := range touched {
		if t, ok := saved[id]; ok {
			if err := sc.SetRow(ctx, id, t); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// save reads the rows a procedure changes.
// TRLC-LINKS: REQ-BRD-015
func save(ctx context.Context, sc Scope) (map[string]string, error) {
	saved := map[string]string{}
	for _, id := range touched {
		t, err := sc.Row(ctx, id)
		if err != nil {
			return nil, err
		}
		saved[id] = t
	}
	return saved, nil
}

// Report is told each event of a procedure as it starts: what it is and
// the share of the procedure's events done before it (0 to 1). Nil: none.
type Report func(text string, done float64)

// tell calls r when there is one.
// TRLC-LINKS: REQ-BRD-015
func (r Report) tell(text string, done float64) {
	if r != nil {
		r(text, done)
	}
}

// ZeroResult is one step's measured zeros, volts.
type ZeroResult struct {
	VdivV float64    `json:"vdiv_v"`
	Was   [2]float64 `json:"was_v"`
	Read  [2]float64 `json:"read_v"`  // a shorted input's reading with the trim in use
	Error [2]float64 `json:"error_v"` // the reading's standard error
	Kept  [2]bool    `json:"kept"`    // the reading is within its error of 0 V: the trim in use stays
	Zero  [2]float64 `json:"zero_v"`  // the trim after
	After [2]float64 `json:"after_v"` // the error left: the reading where kept, else its standard error
	// OffsetError is how far an offset of OffsetDiv divisions moved the
	// trace from where it should (half the difference of the readings at
	// +OffsetDiv and -OffsetDiv), ADC codes, with the built-in slope;
	// OffsetLeft its standard error; OffsetScale the slope's factor after
	// (1: kept, within the error).
	OffsetError [2]float64 `json:"offset_error_codes"`
	OffsetLeft  [2]float64 `json:"offset_left_codes"`
	OffsetScale [2]float64 `json:"offset_scale"`
	OffsetKept  [2]bool    `json:"offset_kept"`
}

// The offset scale's measurement: the readings at ±OffsetDiv divisions,
// OffsetPoints dither points each.
var (
	OffsetDiv    = 3.0
	OffsetPoints = 16
)

// The zero measurement's dither: the offset steps through DitherPoints
// values evenly across ±1 ADC code, DitherRecords records at each after
// the first record (captured across the change) is dropped.
var (
	DitherPoints  = 32
	DitherRecords = 2
	DitherSettle  = 300 * time.Millisecond
)

// ditherReading is both channels' reading at the current V/div vdiv less
// the offset applied, the offset at base volts dithered through points
// values across ±1 code (subtractive dither: each
// reading has its applied offset taken off, so an input sitting on one
// code still resolves to a fraction of one), its standard error from the
// dither points' spread, and the largest codes' spread of a record.
// TRLC-LINKS: REQ-BRD-015
func ditherReading(ctx context.Context, sc Scope, vdiv, base float64, points int, point func(k int)) (mean, se, spread [2]float64, err error) {
	code := analog.RangeVdiv(vdiv) / 25
	var pts [2][]float64
	for k := range points {
		point(k)
		o := base + code*(-1+(2*float64(k)+1)/float64(points))
		for _, id := range []string{"ch1.offset", "ch2.offset"} {
			if err := sc.SetValue(ctx, id, o); err != nil {
				return mean, se, spread, err
			}
		}
		select {
		case <-ctx.Done():
			return mean, se, spread, ctx.Err()
		case <-time.After(DitherSettle):
		}
		if _, _, _, err := sc.Record(ctx); err != nil { // across the change
			return mean, se, spread, err
		}
		var sum [2]float64
		for range DitherRecords {
			m, sp, err := steadyRecord(ctx, sc)
			if err != nil {
				return mean, se, spread, err
			}
			for ch := range 2 {
				sum[ch] += m[ch]
				spread[ch] = math.Max(spread[ch], sp[ch])
			}
		}
		for ch := range 2 {
			pts[ch] = append(pts[ch], sum[ch]/float64(DitherRecords))
		}
	}
	for ch := range 2 {
		var s, sq float64
		for _, v := range pts[ch] {
			s += v
		}
		n := float64(len(pts[ch]))
		mean[ch] = s / n
		for _, v := range pts[ch] {
			sq += (v - mean[ch]) * (v - mean[ch])
		}
		se[ch] = math.Sqrt(sq / (n - 1) / n)
	}
	return mean, se, spread, nil
}

// MeasureZero measures both channels' zero at every step: with both
// inputs shorted to ground (each probe's tip on its ground clip; an open
// input floats a few tenths of a millivolt away on its bias current), DC, 1x, the offset dithered about
// 0 V (ditherReading). An input that reads further than half a division
// from 0 V, or whose codes spread more than 2 codes, is not open: the
// measurement stops and nothing changes. A reading within twice its
// standard error of 0 V keeps the trim in use (a correction would be
// noise); the others set the trim to the trim in use plus the reading.
// The settings are restored after. The result is u with the zeros set.
// Each dither point of each step is one event told to report.
// TRLC-LINKS: REQ-BRD-015
func MeasureZero(ctx context.Context, sc Scope, fe Front, u *analog.UserCal, report Report) (*analog.UserCal, []ZeroResult, error) {
	saved, err := save(ctx, sc)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = restore(context.WithoutCancel(ctx), sc, saved) }()
	for _, set := range [][2]string{
		{"ch1.on", "On"},
		{"ch2.on", "On"},
		{"ch1.coupling", "DC"},
		{"ch2.coupling", "DC"},
		{"ch1.probe", "1x"},
		{"ch2.probe", "1x"},
		{"trig.mode", "Auto"},
		{"acq.mode", "Normal"},
	} {
		if err := sc.SetRow(ctx, set[0], set[1]); err != nil {
			return nil, nil, err
		}
	}
	var out []ZeroResult
	per := 2*OffsetPoints + DitherPoints // events a step
	events := float64(len(Steps) * per)
	for i, v := range Steps {
		report.tell(fmt.Sprintf("Zero calibration: %s, inputs shorted to ground", vdivText(v)), float64(i*per)/events)
		for _, id := range []string{"ch1.vdiv", "ch2.vdiv"} {
			if err := sc.SetValue(ctx, id, v); err != nil {
				return nil, nil, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(Settle):
		}
		// the offset's slope, from the readings either side, then the zero
		var at [2][2]float64 // [side][ch] readings at -OffsetDiv, +OffsetDiv
		var atSE [2][2]float64
		done := 0
		for side, sign := range []float64{-1, 1} {
			m, e, sp, err := ditherReading(ctx, sc, v, sign*OffsetDiv*v, OffsetPoints, func(k int) {
				report.tell(fmt.Sprintf("Zero calibration: %s (%d/%d) offset %+g div, inputs shorted", vdivText(v), i+1, len(Steps), sign*OffsetDiv), float64(i*per+done+k)/events)
			})
			if err != nil {
				return nil, nil, fmt.Errorf("at %g V/div, offset %+g div: %w", v, sign*OffsetDiv, err)
			}
			done += OffsetPoints
			for ch := range 2 {
				if math.Abs(m[ch]) > v || sp[ch] > 2 {
					return nil, nil, fmt.Errorf("input CH%d at %g V/div, offset %+g div, reads %.4g V (codes spread %.1f): is the input shorted to ground? Nothing was changed", ch+1, v, sign*OffsetDiv, m[ch], sp[ch])
				}
			}
			at[side], atSE[side] = m, e
		}
		mean, se, spread, err := ditherReading(ctx, sc, v, 0, DitherPoints, func(k int) {
			report.tell(fmt.Sprintf("Zero calibration: %s (%d/%d), inputs shorted", vdivText(v), i+1, len(Steps)), float64(i*per+done+k)/events)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("at %g V/div: %w", v, err)
		}
		r := ZeroResult{VdivV: v, Read: mean, Error: se}
		var scale [2]float64
		for ch := range 2 {
			code := analog.RangeVdiv(v) / 25
			diff := at[1][ch] - at[0][ch] // the error over 2·OffsetDiv divisions
			diffSE := math.Hypot(atSE[1][ch], atSE[0][ch])
			r.OffsetError[ch], r.OffsetLeft[ch] = diff/2/code, diffSE/2/code
			scale[ch] = 1
			// the trace moved (2·OffsetDiv·v + diff) for 2·OffsetDiv·v asked:
			// the slope is that much too steep
			if r.OffsetKept[ch] = math.Abs(diff) <= 2*diffSE; !r.OffsetKept[ch] {
				scale[ch] = 1 / (1 + diff/(2*OffsetDiv*v))
			} else {
				r.OffsetLeft[ch] = math.Abs(r.OffsetError[ch])
			}
			r.OffsetScale[ch] = scale[ch]
		}
		for ch := range 2 {
			if math.Abs(mean[ch]) > v/2 || spread[ch] > 2 {
				return nil, nil, fmt.Errorf("input CH%d at %g V/div reads %.4g V (codes spread %.1f): is the input shorted to ground? Nothing was changed", ch+1, v, mean[ch], spread[ch])
			}
			r.Was[ch] = fe.ZeroTrimAt(ch, v)
			// the trim is where a shorted input sits without it: reading
			// mean with trim Was, it sits at Was + mean. The trim's DAC
			// excursion goes through the slope, which scale changes: Was
			// keeps its excursion as Was/scale.
			r.Zero[ch] = r.Was[ch] / scale[ch]
			r.After[ch] = math.Abs(mean[ch])
			if r.Kept[ch] = math.Abs(mean[ch]) <= 2*se[ch]; !r.Kept[ch] {
				r.Zero[ch] += mean[ch]
				r.After[ch] = se[ch]
			}
		}
		if u, err = u.WithZeros(v, r.Zero[0], r.Zero[1]); err != nil {
			return nil, nil, fmt.Errorf("at %g V/div: %w", v, err)
		}
		if !r.OffsetKept[0] || !r.OffsetKept[1] {
			// kept at the factory gain: times the gain factor in force
			if u, err = u.WithOffsetScales(v, scale[0]*fe.UserGainAt(0, v), scale[1]*fe.UserGainAt(1, v)); err != nil {
				return nil, nil, fmt.Errorf("at %g V/div: %w", v, err)
			}
		}
		out = append(out, r)
	}
	report.tell("Zero calibration: done", 1)
	return u, out, nil
}

// ZeroSummary is the zero measurement's result as the screen shows it: at
// each step each channel's zero error with the trim it started from
// (the factory's) and the error left, in ADC codes.
// TRLC-LINKS: REQ-BRD-015
func ZeroSummary(steps []ZeroResult) string {
	var b strings.Builder
	b.WriteString("Zero calibration done, inputs shorted: errors in ADC codes, factory > new\n")
	fmt.Fprintf(&b, "            zero CH1     zero CH2     offset %g div CH1 offset %g div CH2\n", OffsetDiv, OffsetDiv)
	zero := func(r ZeroResult, ch int) string {
		code := analog.RangeVdiv(r.VdivV) / 25
		t := fmt.Sprintf("%4.2f > %4.2f", math.Abs(r.Read[ch])/code, r.After[ch]/code)
		if r.Kept[ch] {
			return t + "k"
		}
		return t + " "
	}
	off := func(r ZeroResult, ch int) string {
		t := fmt.Sprintf("%+6.2f > %4.2f", r.OffsetError[ch], r.OffsetLeft[ch])
		if r.OffsetKept[ch] {
			return t + "k"
		}
		return t + " "
	}
	for _, r := range steps {
		fmt.Fprintf(&b, "%-11s %s  %s  %s    %s\n", vdivText(r.VdivV), zero(r, 0), zero(r, 1), off(r, 0), off(r, 1))
	}
	b.WriteString("new: the measurement's error; k: within it, the factory value stays")
	return b.String()
}

// stopped is a procedure's error as the screen shows it: a closed request in
// plain words, otherwise a line a sentence and a line a clause after the first
// colon (with any internal HTTP URL stripped).
// TRLC-LINKS: REQ-BRD-015
func stopped(err error) string {
	if errors.Is(err, context.Canceled) {
		return "the request that started it was closed.\nNothing was changed"
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	t := strings.ReplaceAll(err.Error(), ". ", ".\n")
	return strings.Replace(t, ": ", ":\n", 1)
}

// vdivText is a V/div as the screen shows it: "500 mV/div", "2 V/div".
// TRLC-LINKS: REQ-BRD-015
func vdivText(v float64) string {
	if v < 1 {
		return fmt.Sprintf("%g mV/div", math.Round(v*1e4)/10)
	}
	return fmt.Sprintf("%g V/div", v)
}

// The divisions a known voltage must reach at a step to measure its gain:
// enough for a fraction of a percent, short of the screen's edge with the
// offset at 0 V and the dither.
const (
	pointMinDiv = 1.5
	pointMaxDiv = 3.8
)

// PointSteps are the V/div steps where a known voltage of v volts is a
// gain point: between 1.5 and 3.8 divisions from 0 V.
// TRLC-LINKS: REQ-BRD-015
func PointSteps(v float64) []float64 {
	var out []float64
	for _, s := range Steps {
		if d := math.Abs(v) / s; d >= pointMinDiv && d <= pointMaxDiv {
			out = append(out, s)
		}
	}
	return out
}

// PointResult is a known voltage measured at a step on a channel.
type PointResult struct {
	analog.GainPoint
	ErrorPct float64 `json:"factory_error_pct"` // the factory reading's error
	Factor   float64 `json:"factor"`            // the step's factor after, from all its points
	Points   int     `json:"points"`            // how many points the factor fits
}

// MeasurePoint measures a DC voltage of trueV volts at the inputs of the
// channels chans (0, 1: C1, C2; a battery, a supply read on a meter, a
// reference) at every step where it is a gain point (PointSteps): DC, 1x,
// the offset dithered about 0 V as the zero measurement does. Each step
// adds a point with what the factory calibration read (a user factor in
// force is taken off) and fits the step's factor through its points. A
// reading spreading more than 3 codes is not steady DC, and one whose
// ratio to trueV is outside 0.8 to 1.25 is the wrong voltage or input:
// the measurement stops and nothing changes. The zeros should be measured
// first. The settings are restored after. Each dither point of each step
// is one event told to report.
// TRLC-LINKS: REQ-BRD-015
func MeasurePoint(ctx context.Context, sc Scope, fe Front, u *analog.UserCal, chans []int, trueV float64, comment string, report Report) (*analog.UserCal, []PointResult, error) {
	steps := PointSteps(trueV)
	if len(steps) == 0 {
		return nil, nil, fmt.Errorf("%g V is between 1.5 and 3.8 divisions at no V/div step", trueV)
	}
	saved, err := save(ctx, sc)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = restore(context.WithoutCancel(ctx), sc, saved) }()
	for _, set := range [][2]string{
		{"ch1.coupling", "DC"},
		{"ch2.coupling", "DC"},
		{"ch1.probe", "1x"},
		{"ch2.probe", "1x"},
		{"trig.mode", "Auto"},
		{"acq.mode", "Normal"},
	} {
		if err := sc.SetRow(ctx, set[0], set[1]); err != nil {
			return nil, nil, err
		}
	}
	for _, ch := range chans {
		if err := sc.SetRow(ctx, fmt.Sprintf("ch%d.on", ch+1), "On"); err != nil {
			return nil, nil, err
		}
	}
	var out []PointResult
	events := float64(len(steps) * DitherPoints)
	for i, v := range steps {
		report.tell(fmt.Sprintf("Gain calibration: %g V at %s", trueV, vdivText(v)), float64(i*DitherPoints)/events)
		for _, id := range []string{"ch1.vdiv", "ch2.vdiv"} {
			if err := sc.SetValue(ctx, id, v); err != nil {
				return nil, nil, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(Settle):
		}
		mean, _, spread, err := ditherReading(ctx, sc, v, 0, DitherPoints, func(k int) {
			report.tell(fmt.Sprintf("Gain calibration: %g V at %s (%d/%d)", trueV, vdivText(v), i+1, len(steps)), float64(i*DitherPoints+k)/events)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("at %g V/div: %w", v, err)
		}
		for _, ch := range chans {
			if spread[ch] > 3 {
				return nil, nil, fmt.Errorf("input CH%d's codes spread %.1f at %g V/div: the voltage is not steady DC. Nothing was changed", ch+1, spread[ch], v)
			}
			read := mean[ch] / fe.UserGainAt(ch, v) // what the factory calibration reads
			if read == 0 || !analog.GainFactorOK(trueV/read) {
				return nil, nil, fmt.Errorf("input CH%d at %g V/div reads %.4g V for %g V: the voltage, its sign or the input is wrong. Nothing was changed", ch+1, v, read, trueV)
			}
			p := analog.GainPoint{Ch: ch + 1, VdivV: v, TrueV: trueV, ReadV: read, Comment: comment}
			if u, err = u.WithPoint(p); err != nil {
				return nil, nil, fmt.Errorf("at %g V/div: %w", v, err)
			}
			out = append(out, PointResult{
				GainPoint: p, ErrorPct: (read/trueV - 1) * 100,
				Factor: u.GainAt(ch, v), Points: len(u.PointsAt(ch+1, v)),
			})
		}
	}
	report.tell("Gain calibration: done", 1)
	return u, out, nil
}

// PointSummary is a gain measurement's result as the screen shows it: at
// each step and channel what the factory calibration read, its error and
// the factor fitted through the step's points.
// TRLC-LINKS: REQ-BRD-015
func PointSummary(trueV float64, res []PointResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gain calibration done: %g V\n", trueV)
	b.WriteString("              factory reads   error     factor   points\n")
	for _, r := range res {
		fmt.Fprintf(&b, "CH%d %-10s %10.4f V  %+6.2f %%   %.4f   %d\n", r.Ch, vdivText(r.VdivV), r.ReadV, r.ErrorPct, r.Factor, r.Points)
	}
	b.WriteString("factor: what the factory reading is multiplied by")
	return b.String()
}

// parseVolts reads a V/div row's text ("500mV", "1V").
// TRLC-LINKS: REQ-BRD-015
func parseVolts(t string) (float64, error) {
	mult := 1.0
	switch {
	case len(t) > 2 && t[len(t)-2:] == "mV":
		mult, t = 1e-3, t[:len(t)-2]
	case len(t) > 1 && t[len(t)-1] == 'V':
		t = t[:len(t)-1]
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, fmt.Errorf("reading V/div %q: %w", t, err)
	}
	return v * mult, nil
}

// Service is the user calibration behind the routes: where its file is,
// what it applies, and the scope its procedures drive.
type Service struct {
	// Path is the user calibration file (UserCalFile in the stick's ota/).
	Path  string
	Front Front
	Scope Scope
	// Apply puts a user calibration in force (nil: none).
	Apply func(*analog.UserCal)
	// Busy shows a procedure's progress on the screen (text "": none);
	// nil: not shown.
	Busy func(text string, done float64)
	mu   sync.Mutex // one change at a time

	pmu      sync.Mutex // the progress the route reports
	progress Progress
	shown    int // the result shown's generation: a newer one or a procedure ends its hold
}

// ResultHold is how long a procedure's result stays on the screen.
var ResultHold = time.Minute

// Progress is a procedure's progress, as GET /api/usercal/progress gives
// it: which event it is at and the share of its events done.
type Progress struct {
	Running bool    `json:"running"`
	Text    string  `json:"text,omitempty"`
	Done    float64 `json:"done"`
}

// report is the Report of the procedure about to run: the screen and the
// progress route follow it.
// TRLC-LINKS: REQ-BRD-015
func (s *Service) report(text string, done float64) {
	s.pmu.Lock()
	s.progress = Progress{Running: true, Text: text, Done: done}
	s.shown++ // a result still shown gives way
	s.pmu.Unlock()
	if s.Busy != nil {
		s.Busy(text, done)
	}
}

// finish ends the progress shown: result ("": none) stays on the screen
// for ResultHold and in the route.
// TRLC-LINKS: REQ-BRD-015
func (s *Service) finish(result string) {
	s.pmu.Lock()
	s.progress.Running = false
	if result != "" {
		s.progress.Text, s.progress.Done = result, 1
	}
	s.shown++
	gen := s.shown
	s.pmu.Unlock()
	if s.Busy == nil {
		return
	}
	if result == "" {
		s.Busy("", 0)
		return
	}
	s.Busy(result, -1)
	faults.Keeper{}.After(ResultHold, "the calibration's result", func() {
		s.pmu.Lock()
		still := s.shown == gen
		s.pmu.Unlock()
		if still {
			s.Busy("", 0)
		}
	})
}

// getProgress replies the progress.
// TRLC-LINKS: REQ-BRD-015
func (s *Service) getProgress(w http.ResponseWriter, _ *http.Request) {
	s.pmu.Lock()
	p := s.progress
	s.pmu.Unlock()
	reply(w, http.StatusOK, p)
}

// errRunning refuses a change while a procedure measures.
var errRunning = errors.New("a calibration is already running")

// userCalKey is the replies' calibration field.
const userCalKey = "user_cal"

// Route is a web route: its pattern ("GET /api/usercal") and handler.
type Route struct {
	Pattern string
	Handler http.HandlerFunc
}

// Routes are /api/usercal's: GET the calibration in force, PUT a new one
// (checked, saved, applied), DELETE it (the factory's alone), POST
// /api/usercal/zero to measure the zeros with both inputs shorted to ground (GET
// /api/usercal/progress follows it), POST
// /api/usercal/point?ch=1&volts=1.532&comment=AA+cell to add gain points
// from a known voltage (ch=both: the same source on both inputs) at every
// step it fits, and POST /api/usercal/response?ch=1&comment=10x+probe to
// measure a channel's magnitude response from a fast-edged square wave
// (0.5 to 5 MHz, about 50 % duty).
// TRLC-LINKS: REQ-BRD-015
func (s *Service) Routes() []Route {
	return []Route{
		{"GET /api/usercal", s.get},
		{"GET /api/usercal/progress", s.getProgress},
		{"PUT /api/usercal", s.put},
		{"DELETE /api/usercal", s.del},
		{"POST /api/usercal/zero", s.zero},
		{"POST /api/usercal/point", s.point},
		{"POST /api/usercal/response", s.response},
		{"GET /api/usercal/zero", postOnly},
		{"GET /api/usercal/point", postOnly},
		{"GET /api/usercal/response", postOnly},
	}
}

// postOnly answers a job's address opened in a browser, which found nothing
// there: the job starts with a POST.
// TRLC-LINKS: REQ-BRD-015
func postOnly(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	fail(w, http.StatusMethodNotAllowed, errors.New(r.URL.Path+" starts a calibration job: send it a POST; GET /api/usercal/progress follows the job, GET /api/usercal is the calibration in force"))
}

// reply writes v as JSON with status code.
// TRLC-LINKS: REQ-BRD-015
func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// fail replies err.
// TRLC-LINKS: REQ-BRD-015
func fail(w http.ResponseWriter, code int, err error) {
	reply(w, code, map[string]string{"error": err.Error()})
}

// commit saves u and puts it in force.
// TRLC-LINKS: REQ-BRD-015
func (s *Service) commit(u *analog.UserCal) error {
	if err := analog.SaveUserCal(s.Path, u); err != nil {
		return fmt.Errorf("saving the user calibration: %w", err)
	}
	s.Apply(u)
	return nil
}

// TRLC-LINKS: REQ-BRD-015
func (s *Service) get(w http.ResponseWriter, _ *http.Request) {
	reply(w, http.StatusOK, map[string]any{"file": filepath.Base(s.Path), userCalKey: s.Front.UserCal()})
}

// TRLC-LINKS: REQ-BRD-015
func (s *Service) put(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	u, err := analog.ParseUserCal(raw)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if !s.mu.TryLock() {
		fail(w, http.StatusConflict, errRunning)
		return
	}
	defer s.mu.Unlock()
	if err := s.commit(u); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{userCalKey: s.Front.UserCal()})
}

// TRLC-LINKS: REQ-BRD-015
func (s *Service) del(w http.ResponseWriter, _ *http.Request) {
	if !s.mu.TryLock() {
		fail(w, http.StatusConflict, errRunning)
		return
	}
	defer s.mu.Unlock()
	if err := s.commit(nil); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{userCalKey: nil})
}

// failed, deferred, ends a procedure that a fault in the program ended: it is said
// after head, back puts back what the procedure changed, and the next one can run.
// TRLC-LINKS: REQ-BRD-015
func (s *Service) failed(head string, back func()) {
	if r := recover(); r != nil {
		defer panic(r)
		defer s.finish(head + "a fault in the scope's program")
		back()
	}
}

// TRLC-LINKS: REQ-BRD-015
func (s *Service) zero(w http.ResponseWriter, r *http.Request) {
	if !s.mu.TryLock() {
		fail(w, http.StatusConflict, errRunning)
		return
	}
	defer s.mu.Unlock()
	// measured against the factory zeros, so the result compares with them;
	// the user's gain factors stay
	prev := s.Front.UserCal()
	base := prev.WithoutZeros()
	s.Apply(base)
	defer s.failed("Zero calibration stopped\n", func() { s.Apply(prev) })
	u, steps, err := MeasureZero(r.Context(), s.Scope, s.Front, base, s.report)
	if err != nil {
		s.Apply(prev)
		s.finish("Zero calibration stopped\n" + stopped(err))
		fail(w, http.StatusConflict, err)
		return
	}
	if err := s.commit(u); err != nil {
		s.Apply(prev)
		s.finish("")
		fail(w, http.StatusInternalServerError, err)
		return
	}
	summary := ZeroSummary(steps)
	s.finish(summary)
	reply(w, http.StatusOK, map[string]any{"steps": steps, "summary": summary, userCalKey: s.Front.UserCal()})
}

// TRLC-LINKS: REQ-BRD-015
func (s *Service) point(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var chans []int
	switch q.Get("ch") {
	case "1":
		chans = []int{0}
	case "2":
		chans = []int{1}
	case "both":
		chans = []int{0, 1}
	default:
		fail(w, http.StatusBadRequest, errors.New("ch: 1, 2 or both"))
		return
	}
	volts, err := strconv.ParseFloat(q.Get("volts"), 64)
	if err != nil || math.IsNaN(volts) || math.IsInf(volts, 0) || volts == 0 {
		fail(w, http.StatusBadRequest, errors.New("volts: the voltage at the input, volts"))
		return
	}
	if !s.mu.TryLock() {
		fail(w, http.StatusConflict, errRunning)
		return
	}
	defer s.mu.Unlock()
	defer s.failed("Gain calibration stopped\n", func() {})
	u, res, err := MeasurePoint(r.Context(), s.Scope, s.Front, s.Front.UserCal(), chans, volts, q.Get("comment"), s.report)
	if err != nil {
		s.finish("Gain calibration stopped\n" + stopped(err))
		fail(w, http.StatusConflict, err)
		return
	}
	if err := s.commit(u); err != nil {
		s.finish("")
		fail(w, http.StatusInternalServerError, err)
		return
	}
	summary := PointSummary(volts, res)
	s.finish(summary)
	reply(w, http.StatusOK, map[string]any{"points": res, "summary": summary, userCalKey: s.Front.UserCal()})
}
