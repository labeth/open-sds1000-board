// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package usercal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/labeth/open-sds1000-board/analog"
)

// Response measurement parameters.
var (
	ResponseRecords      = 24                     // records averaged for the harmonic comb
	ResponseTdiv         = 5e-6                   // time/div giving tens of thousands of full-rate samples
	ResponseSettle       = 500 * time.Millisecond // wait after changing timebase, channels and trigger
	ResponseFullRateWait = 6 * time.Second        // wait for the first full-rate record after changing settings
	ResponseMaxDiscards  = 10                     // non-full-rate or short records discarded during collection
)

const (
	respMinF0Hz       = 0.4e6 // lowest accepted fundamental, Hz
	respMaxF0Hz       = 6.0e6 // highest accepted fundamental, Hz
	respMinDivPP      = 2.0   // minimum square amplitude, divisions peak-to-peak
	respCodesPerDiv   = 25.0  // 8-bit display codes per vertical division
	respClipLo        = 0.5   // converter low rail (8-bit code 0)
	respClipHi        = 254.5 // converter high rail (8-bit code 255)
	respMaxEvenRatio  = 0.05  // maximum 2nd or 4th harmonic relative to fundamental
	respMinSNR        = 4.0   // minimum signal-to-floor ratio to keep an odd harmonic
	respWeightCap     = 20.0  // cap on signal-to-floor weight when resampling
	respWinNarrowHz   = 3e6   // local-mean half-window when well-populated, Hz
	respMaxBridgeHz   = 12e6  // maximum frequency gap bridged by linear interpolation for dense combs, Hz
	respMaxGridHz     = 200e6 // highest grid frequency stored, Hz
	respNyquistFrac   = 0.8   // anti-aliasing cap as a fraction of Nyquist
	respAliasMinRatio = 0.30  // smallest m/m' ratio for which an aliased odd harmonic can meaningfully bias m
	respMinF3OverF0   = 5.0   // minimum ratio of measured -3 dB frequency to square fundamental
	respMinCycles     = 4.0   // minimum cycles per record to separate harmonics cleanly
	respMinSamples    = 1024  // fewest samples in one usable raw record
	respSeedRecords   = 4     // leading records kept only long enough to lock f0
	respDFTChunk      = 2048  // sample chunk size for cache-friendly Goertzel evaluation
	rowAcqRun         = "acq.run"
)

// responseOptionalRows are settings rows that MeasureResponse saves and
// restores when present on the scope, ignoring missing-row errors on scopes
// that lack them.
var responseOptionalRows = []string{"ch1.bwl", "ch2.bwl", rowAcqRun}

// keptHarmonic is one odd harmonic kept above the noise floor.
type keptHarmonic struct {
	freq   float64
	h      float64
	weight float64
}

// dftBin holds the precomputed Reinsch Goertzel constants for one angular
// frequency w = 2·pi·freq·sampleS.
type dftBin struct {
	sinW, cosW float64
	coeff      float64 // lambda (w <= pi/2) or mu (w > pi/2)
	high       bool    // w > pi/2
}

// dftState holds the running Reinsch Goertzel state for one bin.
type dftState struct {
	s, u float64
}

// responseFitter accumulates harmonic and noise-floor powers one record at a
// time using a single reusable window buffer so peak memory stays small even
// on 51k-sample records.
type responseFitter struct {
	dfHz    float64
	sampleS float64
	minN    int
	maxN    int

	win    []float64
	winSum float64
	xw     []float64

	seeded   bool
	seedCap  int
	seedRecs []RawRecord
	seedF0s  []float64

	f0       float64
	seedP1   float64
	evalMax  float64
	maxGrid  float64
	maxM     int
	orders   []int
	bins     []dftBin
	harmBins [][3]int
	sumPower []float64
	states   []dftState
	count    int
	drifted  int
}

// FitResponse fits a channel's magnitude response on the dfHz grid (0 uses
// analog.ResponseDfHz, 4 MHz) from full-rate raw records of a ~50 % duty
// square wave (0.5 to 5 MHz) using the harmonic-comb method. Records are
// processed in streaming order with one reusable buffer and ctx is checked
// between records and harmonic blocks.
// TRLC-LINKS: REQ-BRD-015
func FitResponse(ctx context.Context, records []RawRecord, dfHz float64) (analog.ChannelResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(records) == 0 {
		return analog.ChannelResponse{}, errors.New("no records to measure")
	}
	f, err := newResponseFitter(dfHz, len(records))
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	for _, r := range records {
		if err := f.add(ctx, r); err != nil {
			return analog.ChannelResponse{}, err
		}
	}
	return f.finish(ctx)
}

// newResponseFitter validates dfHz and returns a streaming response fitter
// sized to lock f0 from the first min(expected, respSeedRecords) records.
// TRLC-LINKS: REQ-BRD-015
func newResponseFitter(dfHz float64, expected int) (*responseFitter, error) {
	if dfHz == 0 {
		dfHz = analog.ResponseDfHz
	}
	if math.IsNaN(dfHz) || math.IsInf(dfHz, 0) || dfHz < analog.ResponseMinDfHz || dfHz > analog.ResponseMaxDfHz {
		return nil, fmt.Errorf("grid step %g Hz is outside %g to %g Hz", dfHz, analog.ResponseMinDfHz, analog.ResponseMaxDfHz)
	}
	seedCap := min(max(expected, 1), respSeedRecords)
	return &responseFitter{
		dfHz:    dfHz,
		seedCap: seedCap,
	}, nil
}

// collected reports how many records have been accepted so far.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) collected() int {
	if f.seeded {
		return f.count
	}
	return len(f.seedRecs)
}

// reset clears accumulated records and comb state while keeping reusable
// window buffers so a transitional rate or length switch restarts cheaply.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) reset() {
	f.sampleS = 0
	f.minN = 0
	f.maxN = 0
	f.seeded = false
	f.seedRecs = f.seedRecs[:0]
	f.seedF0s = f.seedF0s[:0]
	f.f0 = 0
	f.seedP1 = 0
	f.evalMax = 0
	f.maxGrid = 0
	f.maxM = 0
	f.orders = nil
	f.bins = nil
	f.harmBins = nil
	f.sumPower = nil
	f.states = nil
	f.count = 0
	f.drifted = 0
}

// validateRecord checks that rec is full-rate, unclipped, finite, long enough
// and shares the fitter's sample interval.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) validateRecord(rec RawRecord, idx int) error {
	if !rec.FullRate {
		return errors.New("the record is not at the full sample rate")
	}
	if math.IsNaN(rec.SampleS) || math.IsInf(rec.SampleS, 0) || rec.SampleS <= 0 {
		return fmt.Errorf("record %d has invalid sample interval %g s", idx+1, rec.SampleS)
	}
	if f.sampleS == 0 {
		f.sampleS = rec.SampleS
		f.minN = len(rec.Samples)
		f.maxN = len(rec.Samples)
	} else {
		if !sameSampleInterval(rec.SampleS, f.sampleS) {
			return errors.New("the sample rate changed during capture")
		}
		f.minN = min(f.minN, len(rec.Samples))
		f.maxN = max(f.maxN, len(rec.Samples))
	}
	if len(rec.Samples) < respMinSamples {
		return fmt.Errorf("record %d has only %d samples", idx+1, len(rec.Samples))
	}
	for _, v := range rec.Samples {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("record holds non-finite samples")
		}
		if v <= respClipLo || v >= respClipHi {
			return errors.New("the trace clips: increase V/div or adjust offset so the square stays on screen")
		}
	}
	return nil
}

// windowInto removes samples' mean and multiplies by a periodic Hann window
// into f's single reusable buffer, returning the windowed slice and window sum.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) windowInto(samples []float64) ([]float64, float64) {
	n := len(samples)
	if len(f.win) != n {
		f.win, f.winSum = hannWindow(n)
	}
	if cap(f.xw) < n {
		f.xw = make([]float64, n)
	}
	xw := f.xw[:n]
	var sum float64
	for _, v := range samples {
		sum += v
	}
	mean := sum / float64(n)
	for i, v := range samples {
		xw[i] = (v - mean) * f.win[i]
	}
	return xw, f.winSum
}

// add validates and ingests one raw record: the first seedCap records lock f0
// and initialize the harmonic comb, after which each record is accumulated and
// immediately dropped.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) add(ctx context.Context, rec RawRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.validateRecord(rec, f.collected()); err != nil {
		return err
	}
	if !f.seeded {
		f.seedRecs = append(f.seedRecs, rec)
		if len(f.seedRecs) < f.seedCap {
			return nil
		}
		return f.lockFundamental(ctx)
	}
	return f.accumRecord(ctx, rec)
}

// lockFundamental estimates f0 from the seed records via FFT, refines it via
// exact single-bin DFT across the seed records, builds the harmonic comb plan,
// accumulates the seed records, and drops them so they are not retained.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) lockFundamental(ctx context.Context) error {
	m := nextPow2(f.maxN)
	re, im := make([]float64, m), make([]float64, m)
	f.seedF0s = make([]float64, len(f.seedRecs))
	for i, r := range f.seedRecs {
		if err := ctx.Err(); err != nil {
			return err
		}
		xw, _ := f.windowInto(r.Samples)
		f0i, ok := fftPeakF0(xw, f.sampleS, re, im)
		if !ok {
			return errors.New("no steady square found: input is silent")
		}
		f.seedF0s[i] = f0i
	}

	f0, err := f.refineSeedFundamental(ctx)
	if err != nil {
		return err
	}
	f.f0 = f0
	f.buildCombPlan()
	f.seeded = true

	seeds := f.seedRecs
	f.seedRecs = nil
	f.seedF0s = nil
	for _, r := range seeds {
		if err := f.accumRecord(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// refineSeedFundamental checks the seed FFT estimates and polishes f0 across
// the seed records with narrowing parabolic steps on exact DFT power.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) refineSeedFundamental(ctx context.Context) (float64, error) {
	sorted := slices.Clone(f.seedF0s)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	f0 := sorted[mid]
	if len(sorted)%2 == 0 {
		f0 = 0.5 * (sorted[mid-1] + sorted[mid])
	}
	if f0 < respMinF0Hz || f0 > respMaxF0Hz {
		return 0, fmt.Errorf("no steady square found: fundamental %.3g MHz is outside %.1f to %.0f MHz", f0/1e6, respMinF0Hz/1e6, respMaxF0Hz/1e6)
	}
	if len(f.seedF0s) >= 4 {
		closeCount := 0
		for _, fi := range f.seedF0s {
			if math.Abs(fi-f0) <= 0.02*f0 {
				closeCount++
			}
		}
		if closeCount*5 < len(f.seedF0s)*4 {
			return 0, errors.New("no steady square found: fundamental frequency is not steady across records")
		}
	}
	span := float64(f.minN) * f.sampleS
	if f0*span < respMinCycles {
		return 0, errors.New("record is too short for the square frequency")
	}
	nyquist := 0.5 / f.sampleS
	if 4.5*f0 >= nyquist {
		return 0, errors.New("the sample rate is too low for this square frequency")
	}
	for stepIdx, frac := range [3]float64{0.2, 0.04, 0.005} {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		step := frac / span
		useMulti := stepIdx > 0 && 5.5*f0 < nyquist
		var pLo, pMid, pHi float64
		for _, r := range f.seedRecs {
			xw, cg := f.windowInto(r.Samples)
			scale2 := (2 / cg) * (2 / cg)
			lo, md, hi, err := harmonicTriplePower(ctx, xw, f0, step, f.sampleS, useMulti)
			if err != nil {
				return 0, err
			}
			pLo += scale2 * lo
			pMid += scale2 * md
			pHi += scale2 * hi
		}
		if pMid <= 0 {
			break
		}
		a, b, c := math.Log(pLo+1e-60), math.Log(pMid+1e-60), math.Log(pHi+1e-60)
		if denom := a - 2*b + c; denom < 0 {
			delta := max(-1.0, min(1.0, 0.5*(a-c)/denom))
			f0 += delta * step
		}
	}
	if f0 < respMinF0Hz || f0 > respMaxF0Hz {
		return 0, fmt.Errorf("no steady square found: fundamental %.3g MHz is outside %.1f to %.0f MHz", f0/1e6, respMinF0Hz/1e6, respMaxF0Hz/1e6)
	}
	var sumP1 float64
	w1 := 2 * math.Pi * f0 * f.sampleS
	for _, r := range f.seedRecs {
		xw, cg := f.windowInto(r.Samples)
		scale := 2 / cg
		sumP1 += scale * scale * dftMag2(xw, w1)
	}
	f.seedP1 = sumP1 / float64(len(f.seedRecs))
	return f0, nil
}

// buildCombPlan builds the deduplicated DFT bin list for harmonics 1, 2, 4 and
// odd harmonics 3, 5, ... up to evalMax <= 0.8·Nyquist, along with both
// flanking inter-harmonic noise bins (m-0.5)·f0 and (m+0.5)·f0.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) buildCombPlan() {
	nyquist := 0.5 / f.sampleS
	nyqCap := respNyquistFrac * nyquist
	f.maxGrid = math.Min(math.Min(respMaxGridHz, nyqCap), float64(analog.ResponseMaxPoints-1)*f.dfHz)
	f.evalMax = math.Min(f.maxGrid+math.Max(respWinNarrowHz, 2*f.f0), nyqCap)

	orders := []int{1, 2, 4}
	maxM := 1
	for m := 3; ; m += 2 {
		freq := float64(m) * f.f0
		if freq > f.evalMax || (float64(m)+0.5)*f.f0 >= nyquist {
			break
		}
		orders = append(orders, m)
		maxM = m
	}
	f.orders = orders
	f.maxM = maxM

	idxByHalf := make(map[int]int, 3*len(orders))
	addHalf := func(half int) int {
		if idx, ok := idxByHalf[half]; ok {
			return idx
		}
		idx := len(f.bins)
		idxByHalf[half] = idx
		freq := 0.5 * float64(half) * f.f0
		f.bins = append(f.bins, newDFTBin(2*math.Pi*freq*f.sampleS))
		return idx
	}
	f.harmBins = make([][3]int, len(orders))
	for i, m := range orders {
		f.harmBins[i] = [3]int{
			addHalf(2 * m),
			addHalf(2*m - 1),
			addHalf(2*m + 1),
		}
	}
	f.sumPower = make([]float64, len(f.bins))
	f.states = make([]dftState, len(f.bins))
}

// accumRecord checks per-record fundamental steadiness against the Hann-lobe
// tolerance and accumulates all comb harmonic and noise-floor powers for rec.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) accumRecord(ctx context.Context, rec RawRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	xw, cg := f.windowInto(rec.Samples)
	span := float64(len(rec.Samples)) * f.sampleS
	tolF0 := 0.25 / (span * float64(f.maxM))
	fr, ok, err := refineRecordF0(ctx, xw, cg, f.f0, f.sampleS, f.seedP1)
	if err != nil {
		return err
	}
	if !ok || math.Abs(fr-f.f0) > tolF0 {
		f.drifted++
	}
	if err := evalDFTBins(ctx, xw, f.bins, f.states); err != nil {
		return err
	}
	scale2 := (2 / cg) * (2 / cg)
	for i, b := range f.bins {
		f.sumPower[i] += scale2 * f.states[i].mag2(b)
	}
	f.count++
	return nil
}

// refineRecordF0 refines a single windowed record's fundamental starting at f0
// using narrowing parabolic DFT steps (m=1, then m=1,3,5 when below Nyquist).
// Returns ok=false if the fundamental power collapses or has no local peak
// within ±0.2/span of f0.
// TRLC-LINKS: REQ-BRD-015
func refineRecordF0(ctx context.Context, xw []float64, cg, f0, sampleS, seedP1 float64) (float64, bool, error) {
	span := float64(len(xw)) * sampleS
	nyquist := 0.5 / sampleS
	scale2 := (2 / cg) * (2 / cg)
	fr := f0
	for stepIdx, frac := range [3]float64{0.2, 0.04, 0.005} {
		step := frac / span
		useMulti := stepIdx > 0 && 5.5*fr < nyquist
		pLo, pMid, pHi, err := harmonicTriplePower(ctx, xw, fr, step, sampleS, useMulti)
		if err != nil {
			return 0, false, err
		}
		if stepIdx == 0 && (pMid <= 0 || scale2*pMid < 0.25*seedP1) {
			return 0, false, nil
		}
		if pMid <= 0 {
			break
		}
		a, b, c := math.Log(pLo+1e-60), math.Log(pMid+1e-60), math.Log(pHi+1e-60)
		denom := a - 2*b + c
		if denom >= 0 {
			if stepIdx == 0 {
				return 0, false, nil
			}
			break
		}
		delta := max(-1.0, min(1.0, 0.5*(a-c)/denom))
		fr += delta * step
	}
	return fr, true, nil
}

// harmonicTriplePower evaluates unnormalized DFT power at f-step, f, and f+step
// for the fundamental (and, when multi is true, adds the 3rd and 5th odd
// harmonics at m·(f±step) to sharpen curvature without biasing the peak).
// TRLC-LINKS: REQ-BRD-015
func harmonicTriplePower(ctx context.Context, xw []float64, f, step, sampleS float64, multi bool) (pLo, pMid, pHi float64, err error) {
	var bins [9]dftBin
	var states [9]dftState
	triple := func(m float64) [3]dftBin {
		return [3]dftBin{
			newDFTBin(2 * math.Pi * m * (f - step) * sampleS),
			newDFTBin(2 * math.Pi * m * f * sampleS),
			newDFTBin(2 * math.Pi * m * (f + step) * sampleS),
		}
	}
	t1 := triple(1)
	bins[0], bins[1], bins[2] = t1[0], t1[1], t1[2]
	b, st := bins[:3], states[:3]
	if multi {
		t3 := triple(3)
		t5 := triple(5)
		bins[3], bins[4], bins[5] = t3[0], t3[1], t3[2]
		bins[6], bins[7], bins[8] = t5[0], t5[1], t5[2]
		b, st = bins[:], states[:]
	}
	if err := evalDFTBins(ctx, xw, b, st); err != nil {
		return 0, 0, 0, err
	}
	pLo = states[0].mag2(bins[0])
	pMid = states[1].mag2(bins[1])
	pHi = states[2].mag2(bins[2])
	if multi {
		pLo += states[3].mag2(bins[3])
		pMid += states[4].mag2(bins[4])
		pHi += states[5].mag2(bins[5])
		pLo += states[6].mag2(bins[6])
		pMid += states[7].mag2(bins[7])
		pHi += states[8].mag2(bins[8])
	}
	return pLo, pMid, pHi, nil
}

// finish completes the fit after all records are ingested: verifies steadiness,
// fundamental SNR/amplitude, 50 % duty, filters aliased odd harmonics,
// resamples onto the grid, and rejects squares too fast for the measured -3 dB.
// TRLC-LINKS: REQ-BRD-015
func (f *responseFitter) finish(ctx context.Context) (analog.ChannelResponse, error) {
	if err := ctx.Err(); err != nil {
		return analog.ChannelResponse{}, err
	}
	if f.collected() == 0 {
		return analog.ChannelResponse{}, errors.New("no records to measure")
	}
	if !f.seeded {
		if err := f.lockFundamental(ctx); err != nil {
			return analog.ChannelResponse{}, err
		}
	}
	if f.count >= 2 && f.drifted*5 > f.count {
		return analog.ChannelResponse{}, errors.New("no steady square found: fundamental frequency is not steady across records")
	}
	invN := 1.0 / float64(f.count)
	ampAndFloor := func(orderIdx int) (amp, floor float64) {
		hb := f.harmBins[orderIdx]
		sigP := f.sumPower[hb[0]] * invN
		noiseP := math.Min(f.sumPower[hb[1]], f.sumPower[hb[2]]) * invN
		floor = math.Sqrt(math.Max(0, noiseP))
		amp = math.Sqrt(math.Max(0, sigP-noiseP))
		return amp, floor
	}
	a1, floor1 := ampAndFloor(0)
	if a1 <= 0 || a1 < respMinSNR*floor1 {
		return analog.ChannelResponse{}, errors.New("no steady square found: fundamental is not above the noise floor")
	}
	vppCodes := (math.Pi / 2) * a1
	if vppCodes < respMinDivPP*respCodesPerDiv {
		return analog.ChannelResponse{}, fmt.Errorf("no steady square found: amplitude is %.2f divisions peak to peak, need at least %.0f divisions", vppCodes/respCodesPerDiv, respMinDivPP)
	}
	a2, _ := ampAndFloor(1)
	a4, _ := ampAndFloor(2)
	if a2 > respMaxEvenRatio*a1 || a4 > respMaxEvenRatio*a1 {
		return analog.ChannelResponse{}, fmt.Errorf("not a 50 %% duty square wave: even harmonics are %.1f %% (2nd) and %.1f %% (4th) of the fundamental (limit 5 %%)", 100*a2/a1, 100*a4/a1)
	}

	fs := 1.0 / f.sampleS
	span := float64(f.minN) * f.sampleS
	kept := []keptHarmonic{{freq: f.f0, h: 1, weight: snrWeight(a1, floor1)}}
	for idx := 3; idx < len(f.orders); idx++ {
		m := f.orders[idx]
		am, fl := ampAndFloor(idx)
		if harmonicAliased(m, f.f0, fs, span, a1, fl) {
			continue
		}
		if am > 0 && am >= respMinSNR*fl {
			kept = append(kept, keptHarmonic{
				freq:   float64(m) * f.f0,
				h:      (am * float64(m)) / a1,
				weight: snrWeight(am, fl),
			})
		}
	}
	h, err := resampleComb(kept, f.dfHz, f.f0, f.maxGrid)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	f3 := responseF3Hz(h, f.dfHz)
	if f3 > 0 && f3 < respMinF3OverF0*f.f0 {
		return analog.ChannelResponse{}, fmt.Errorf("measured -3 dB (%.1f MHz) is below %.0fx the %.3g MHz square: use a slower square, about f3/10", f3/1e6, respMinF3OverF0, f.f0/1e6)
	}
	return analog.ChannelResponse{
		DfHz:     f.dfHz,
		H:        h,
		F3Hz:     f3,
		SourceHz: f.f0,
	}, nil
}

// harmonicAliased reports whether an above-Nyquist odd harmonic m' whose ideal
// amplitude a1/m' exceeds floor and whose ratio m/m' reaches respAliasMinRatio
// folds within 2/span of harmonic m (|k·fs ± m'·f0 − m·f0| <= 2/span).
// TRLC-LINKS: REQ-BRD-015
func harmonicAliased(m int, f0, fs, span, a1, floor float64) bool {
	maxMPrimeF := math.Floor(float64(m) / respAliasMinRatio)
	if floor > 0 && a1 > 0 {
		maxMPrimeF = math.Min(maxMPrimeF, math.Floor(a1/floor))
	}
	maxMPrime := int(maxMPrimeF)
	nyquist := 0.5 * fs
	minMPrime := int(math.Floor(nyquist/f0)) + 1
	if minMPrime%2 == 0 {
		minMPrime++
	}
	if maxMPrime < minMPrime {
		return false
	}
	freq := float64(m) * f0
	tol := 2.0 / span
	for k := 1; ; k++ {
		kfs := float64(k) * fs
		if kfs-freq > float64(maxMPrime)*f0+tol {
			break
		}
		for _, target := range [2]float64{kfs - freq, kfs + freq} {
			mp := 2*int(math.Floor(target/(2*f0))) + 1
			if mp < minMPrime || mp > maxMPrime {
				continue
			}
			if math.Abs(float64(mp)*f0-target) <= tol {
				return true
			}
		}
	}
	return false
}

// snrWeight maps signal-to-floor ratio to a capped resampling weight.
// TRLC-LINKS: REQ-BRD-015
func snrWeight(amp, floor float64) float64 {
	if floor <= 0 {
		return respWeightCap
	}
	return math.Min(amp/floor, respWeightCap)
}

// resampleComb resamples kept harmonics onto 0, dfHz, 2·dfHz, ... using a
// weighted local mean where the ±3 MHz window holds harmonics on both sides
// of fg, and linear interpolation in frequency between the nearest kept
// harmonics below and above (with h=1 at 0 Hz as the lower anchor) otherwise,
// up to the highest grid frequency <= maxGridHz with kept harmonics at or
// above it (at most respMaxGridHz).
// TRLC-LINKS: REQ-BRD-015
func resampleComb(kept []keptHarmonic, dfHz, f0, maxGridHz float64) ([]float64, error) {
	if len(kept) < 2 {
		return nil, fmt.Errorf("measured response has fewer than %d points: not enough level at high frequency", analog.ResponseMinPoints)
	}
	if maxGridHz <= 0 || maxGridHz > respMaxGridHz {
		maxGridHz = respMaxGridHz
	}
	maxGrid := math.Min(maxGridHz, float64(analog.ResponseMaxPoints-1)*dfHz)
	maxKept := kept[len(kept)-1].freq
	kMax := 0
	for k := 1; float64(k)*dfHz <= maxGrid*(1+1e-9); k++ {
		fg := float64(k) * dfHz
		if fg <= maxKept {
			kMax = k
		}
	}
	h := make([]float64, 0, kMax+1)
	h = append(h, 1.0)
	maxBridge := math.Max(respMaxBridgeHz, 4*f0*(1+1e-9))
	for k := 1; k <= kMax; k++ {
		fg := float64(k) * dfHz
		v, ok := localWeightedMean(kept, fg, respWinNarrowHz)
		if !ok {
			v, ok = interpolateHarmonics(kept, fg, maxBridge)
			if !ok {
				break
			}
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v < analog.ResponseMinH || v > analog.ResponseMaxH {
			return nil, fmt.Errorf("measured response at %.0f MHz is %.4g, outside %.2g to %.2g", fg/1e6, v, analog.ResponseMinH, analog.ResponseMaxH)
		}
		h = append(h, v)
	}
	if len(h) < analog.ResponseMinPoints {
		return nil, fmt.Errorf("measured response has only %d points (up to %.0f MHz), need at least %d: not enough level at high frequency", len(h), float64(len(h)-1)*dfHz/1e6, analog.ResponseMinPoints)
	}
	return h, nil
}

// localWeightedMean is the weighted mean of kept harmonics within halfWin Hz
// of fg, kept only when the window holds harmonics on both sides of fg so
// one-sided windows at notches or table ends fall through to interpolation.
// TRLC-LINKS: REQ-BRD-015
func localWeightedMean(kept []keptHarmonic, fg, halfWin float64) (float64, bool) {
	var (
		sumWH, sumW        float64
		hasBelow, hasAbove bool
	)
	for _, kh := range kept {
		if math.Abs(kh.freq-fg) <= halfWin {
			sumWH += kh.weight * kh.h
			sumW += kh.weight
			switch {
			case kh.freq < fg:
				hasBelow = true
			case kh.freq > fg:
				hasAbove = true
			}
		}
	}
	if sumW == 0 || !hasBelow || !hasAbove {
		return 0, false
	}
	return sumWH / sumW, true
}

// interpolateHarmonics linearly interpolates in frequency between the nearest
// kept harmonics below and above fg (with h=1 at 0 Hz as the lower anchor),
// returning false when no kept harmonic sits at or above fg or when the
// bracketing harmonics are more than maxSpan apart.
// TRLC-LINKS: REQ-BRD-015
func interpolateHarmonics(kept []keptHarmonic, fg, maxSpan float64) (float64, bool) {
	loF, loH := 0.0, 1.0
	hasHi := false
	var hiF, hiH float64
	for _, kh := range kept {
		if kh.freq == fg {
			return kh.h, true
		}
		if kh.freq < fg {
			loF, loH = kh.freq, kh.h
		} else {
			hiF, hiH, hasHi = kh.freq, kh.h, true
			break
		}
	}
	if !hasHi || hiF-loF > maxSpan {
		return 0, false
	}
	t := (fg - loF) / (hiF - loF)
	return loH + t*(hiH-loH), true
}

// responseF3Hz returns the first -3 dB crossing of h on the dfHz grid by
// linear interpolation in dB, or 0 if h never drops to -3 dB inside the table.
// TRLC-LINKS: REQ-BRD-015
func responseF3Hz(h []float64, dfHz float64) float64 {
	if len(h) < 2 {
		return 0
	}
	prevDB := 20 * math.Log10(h[0])
	for i := 1; i < len(h); i++ {
		db := 20 * math.Log10(h[i])
		if prevDB > -3 && db <= -3 {
			frac := (-3 - prevDB) / (db - prevDB)
			return (float64(i-1) + frac) * dfHz
		}
		prevDB = db
	}
	return 0
}

// newDFTBin precomputes Reinsch Goertzel constants for angular frequency w.
// TRLC-LINKS: REQ-BRD-015
func newDFTBin(w float64) dftBin {
	sinW, cosW := math.Sincos(w)
	if w <= math.Pi/2 {
		sh := math.Sin(0.5 * w)
		return dftBin{sinW: sinW, cosW: cosW, coeff: 4 * sh * sh}
	}
	ch := math.Cos(0.5 * w)
	return dftBin{sinW: sinW, cosW: cosW, coeff: 4 * ch * ch, high: true}
}

// mag2 finishes Reinsch's recurrence for bin b and returns |X(w)|^2.
// TRLC-LINKS: REQ-BRD-015
func (st dftState) mag2(b dftBin) float64 {
	if !b.high {
		re := st.s*(0.5*b.coeff) + b.cosW*st.u
		im := b.sinW * (st.s - st.u)
		return re*re + im*im
	}
	re := st.s*(0.5*b.coeff) - b.cosW*st.u
	im := b.sinW * (st.u - st.s)
	return re*re + im*im
}

// evalDFTBins advances Reinsch's Goertzel recurrence for all bins across x in
// L1-cache-friendly chunks, pairing four same-band bins at a time and checking
// ctx between harmonic blocks.
// TRLC-LINKS: REQ-BRD-015
func evalDFTBins(ctx context.Context, x []float64, bins []dftBin, states []dftState) error {
	if len(states) < len(bins) {
		return errors.New("dft state buffer shorter than bin list")
	}
	clear(states)
	for off := 0; off < len(x); off += respDFTChunk {
		chunk := x[off:min(off+respDFTChunk, len(x))]
		nextCheck := 0
		for i := 0; i < len(bins) && i < len(states); {
			if i >= nextCheck {
				if err := ctx.Err(); err != nil {
					return err
				}
				nextCheck = i + 32
			}
			remBins, remStates := bins[i:], states[i:]
			if len(remBins) >= 4 && len(remStates) >= 4 {
				b := (*[4]dftBin)(remBins)
				st := (*[4]dftState)(remStates)
				if !b[0].high && !b[1].high && !b[2].high && !b[3].high {
					c0, c1, c2, c3 := b[0].coeff, b[1].coeff, b[2].coeff, b[3].coeff
					s0, u0 := st[0].s, st[0].u
					s1, u1 := st[1].s, st[1].u
					s2, u2 := st[2].s, st[2].u
					s3, u3 := st[3].s, st[3].u
					for _, v := range chunk {
						u0 += v - c0*s0
						s0 += u0
						u1 += v - c1*s1
						s1 += u1
						u2 += v - c2*s2
						s2 += u2
						u3 += v - c3*s3
						s3 += u3
					}
					st[0] = dftState{s: s0, u: u0}
					st[1] = dftState{s: s1, u: u1}
					st[2] = dftState{s: s2, u: u2}
					st[3] = dftState{s: s3, u: u3}
					i += 4
					continue
				}
				if b[0].high && b[1].high && b[2].high && b[3].high {
					c0, c1, c2, c3 := b[0].coeff, b[1].coeff, b[2].coeff, b[3].coeff
					s0, u0 := st[0].s, st[0].u
					s1, u1 := st[1].s, st[1].u
					s2, u2 := st[2].s, st[2].u
					s3, u3 := st[3].s, st[3].u
					for _, v := range chunk {
						u0 = v - u0 + c0*s0
						s0 = u0 - s0
						u1 = v - u1 + c1*s1
						s1 = u1 - s1
						u2 = v - u2 + c2*s2
						s2 = u2 - s2
						u3 = v - u3 + c3*s3
						s3 = u3 - s3
					}
					st[0] = dftState{s: s0, u: u0}
					st[1] = dftState{s: s1, u: u1}
					st[2] = dftState{s: s2, u: u2}
					st[3] = dftState{s: s3, u: u3}
					i += 4
					continue
				}
			}
			c := bins[i].coeff
			s, u := states[i].s, states[i].u
			if bins[i].high {
				for _, v := range chunk {
					u = v - u + c*s
					s = u - s
				}
			} else {
				for _, v := range chunk {
					u += v - c*s
					s += u
				}
			}
			states[i] = dftState{s: s, u: u}
			i++
		}
	}
	return ctx.Err()
}

// dftMag2 returns |sum_{n=0}^{N-1} x[n]·exp(-j·w·n)|^2 using Reinsch's
// modified Goertzel recurrence (accurate across the whole [0, pi] band).
// TRLC-LINKS: REQ-BRD-015
func dftMag2(x []float64, w float64) float64 {
	b := newDFTBin(w)
	var s, u float64
	if !b.high {
		c := b.coeff
		for _, v := range x {
			u = v + u - c*s
			s += u
		}
		return (dftState{s: s, u: u}).mag2(b)
	}
	c := b.coeff
	for _, v := range x {
		u = v - u + c*s
		s = u - s
	}
	return (dftState{s: s, u: u}).mag2(b)
}

// hannWindow returns the periodic Hann window of length n and its sum.
// TRLC-LINKS: REQ-BRD-015
func hannWindow(n int) ([]float64, float64) {
	w := make([]float64, n)
	var sum float64
	step := 2 * math.Pi / float64(n)
	for i := range n {
		v := 0.5 * (1 - math.Cos(step*float64(i)))
		w[i] = v
		sum += v
	}
	return w, sum
}

// nextPow2 returns the smallest power of two >= n.
// TRLC-LINKS: REQ-BRD-015
func nextPow2(n int) int {
	m := 1
	for m < n {
		m <<= 1
	}
	return m
}

// fftPeakF0 estimates a windowed record's dominant positive frequency via a
// zero-padded radix-2 FFT and log-magnitude parabolic peak interpolation.
// TRLC-LINKS: REQ-BRD-015
func fftPeakF0(xw []float64, sampleS float64, re, im []float64) (float64, bool) {
	m := len(re)
	copy(re, xw)
	clear(re[len(xw):])
	clear(im)
	fftRadix2(re, im)
	half := m / 2
	bestK := 1
	bestMag2 := 0.0
	for k := 1; k < half-1; k++ {
		p := re[k]*re[k] + im[k]*im[k]
		if p > bestMag2 {
			bestMag2 = p
			bestK = k
		}
	}
	if bestMag2 <= 0 {
		return 0, false
	}
	delta := 0.0
	if bestK > 1 && bestK < half-2 {
		p0 := re[bestK-1]*re[bestK-1] + im[bestK-1]*im[bestK-1]
		p2 := re[bestK+1]*re[bestK+1] + im[bestK+1]*im[bestK+1]
		a, b, c := 0.5*math.Log(p0+1e-60), 0.5*math.Log(bestMag2+1e-60), 0.5*math.Log(p2+1e-60)
		if denom := a - 2*b + c; denom < 0 {
			delta = max(-0.5, min(0.5, 0.5*(a-c)/denom))
		}
	}
	return (float64(bestK) + delta) / (float64(m) * sampleS), true
}

// fftRadix2 runs an in-place forward radix-2 Cooley-Tukey FFT; len(re) must be
// a power of two and equal to len(im).
// TRLC-LINKS: REQ-BRD-015
func fftRadix2(re, im []float64) {
	n := len(re)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		ang := -2 * math.Pi / float64(size)
		wi, wr := math.Sincos(ang)
		for i := 0; i < n; i += size {
			cr, ci := 1.0, 0.0
			for k := range half {
				a, b := i+k, i+k+half
				xr := re[b]*cr - im[b]*ci
				xi := re[b]*ci + im[b]*cr
				re[b] = re[a] - xr
				im[b] = im[a] - xi
				re[a] += xr
				im[a] += xi
				cr, ci = cr*wr-ci*wi, cr*wi+ci*wr
			}
		}
	}
}

// parseProbe reads a probe row's text ("1x", "10x", "2.5x").
// TRLC-LINKS: REQ-BRD-015
func parseProbe(t string) (float64, error) {
	s := strings.TrimSpace(t)
	s = strings.TrimSuffix(s, "x")
	s = strings.TrimSuffix(s, "X")
	s = strings.TrimSuffix(s, "×")
	s = strings.TrimPrefix(s, "×")
	s = strings.TrimSpace(s)
	p, err := strconv.ParseFloat(s, 64)
	if err != nil || !analog.ProbeOK(p) {
		return 0, fmt.Errorf("reading probe %q: invalid probe factor", t)
	}
	return p, nil
}

// sameSampleInterval reports whether a and b agree within 0.1 %.
// TRLC-LINKS: REQ-BRD-015
func sameSampleInterval(a, b float64) bool {
	return math.Abs(a-b) <= 1e-3*b
}

// rawRecordOK reports whether rec is at the full sample rate with a valid
// sample interval and at least minSamples samples.
// TRLC-LINKS: REQ-BRD-015
func rawRecordOK(rec RawRecord, minSamples int) bool {
	return rec.FullRate &&
		rec.SampleS > 0 && !math.IsNaN(rec.SampleS) && !math.IsInf(rec.SampleS, 0) &&
		len(rec.Samples) >= minSamples
}

// formatSampleInterval formats a sample interval in seconds for operator
// messages (e.g. "16 ns", "1 us").
// TRLC-LINKS: REQ-BRD-015
func formatSampleInterval(s float64) string {
	if math.IsNaN(s) || math.IsInf(s, 0) || s <= 0 {
		return fmt.Sprintf("%g s", s)
	}
	switch {
	case s < 1e-6:
		return fmt.Sprintf("%.3g ns", s*1e9)
	case s < 1e-3:
		return fmt.Sprintf("%.3g us", s*1e6)
	case s < 1:
		return fmt.Sprintf("%.3g ms", s*1e3)
	default:
		return fmt.Sprintf("%.3g s", s)
	}
}

// noFullRateError describes what the scope gave when no steady full-rate
// record with enough samples arrived within ResponseFullRateWait.
// TRLC-LINKS: REQ-BRD-015
func noFullRateError(rec RawRecord) error {
	iv := formatSampleInterval(rec.SampleS)
	if rec.FullRate && len(rec.Samples) < respMinSamples {
		return fmt.Errorf("no full-rate record arrived with enough samples (scope gave %s sample interval, %d samples): one channel at the full rate is needed. Nothing was changed", iv, len(rec.Samples))
	}
	if rec.FullRate {
		return fmt.Errorf("no steady full-rate record arrived (scope gave %s sample interval, %d samples): one channel at the full rate is needed. Nothing was changed", iv, len(rec.Samples))
	}
	return fmt.Errorf("no full-rate record arrived (scope gave %s sample interval): one channel at the full rate is needed. Nothing was changed", iv)
}

// rejectedRecordError describes why a record exceeded the discard limit during
// collection.
// TRLC-LINKS: REQ-BRD-015
func rejectedRecordError(rec RawRecord) error {
	if !rec.FullRate {
		return errors.New("the record is not at the full sample rate. Nothing was changed")
	}
	if math.IsNaN(rec.SampleS) || math.IsInf(rec.SampleS, 0) || rec.SampleS <= 0 {
		return fmt.Errorf("record has invalid sample interval %g s. Nothing was changed", rec.SampleS)
	}
	return fmt.Errorf("the record has only %d samples. Nothing was changed", len(rec.Samples))
}

// waitForFullRate discards stale or transitional records after the settings
// change until two consecutive full-rate records arrive with matching sample
// interval and length (for up to ResponseFullRateWait), returning the second
// record's sequence number, sample interval, and sample count.
// TRLC-LINKS: REQ-BRD-015
func waitForFullRate(ctx context.Context, sc Scope, ch int) (lastSeq uint64, sampleS float64, n int, err error) {
	deadline := time.Now().Add(ResponseFullRateWait)
	var (
		havePrev    bool
		prevSampleS float64
		prevN       int
	)
	for {
		if err := ctx.Err(); err != nil {
			return 0, 0, 0, err
		}
		t0 := time.Now()
		rec, err := sc.RawRecord(ctx, ch-1, lastSeq)
		if err != nil {
			return 0, 0, 0, err
		}
		lastSeq = rec.Seq
		if rawRecordOK(rec, respMinSamples) {
			if havePrev && sameSampleInterval(rec.SampleS, prevSampleS) && len(rec.Samples) == prevN {
				return lastSeq, rec.SampleS, len(rec.Samples), nil
			}
			firstCandidate := !havePrev
			havePrev, prevSampleS, prevN = true, rec.SampleS, len(rec.Samples)
			if firstCandidate {
				continue // immediately fetch the confirming frame without waiting
			}
		} else {
			havePrev = false
		}
		if !time.Now().Before(deadline) {
			return 0, 0, 0, noFullRateError(rec)
		}
		if !havePrev {
			pad := min(10*time.Millisecond-time.Since(t0), time.Until(deadline))
			if pad <= 0 {
				continue
			}
			select {
			case <-ctx.Done():
				return 0, 0, 0, ctx.Err()
			case <-time.After(pad):
			}
		}
	}
}

// saveOptional reads optional rows that not every scope carries, returning
// ctx.Err() on cancellation and ignoring missing-row errors otherwise.
// TRLC-LINKS: REQ-BRD-015
func saveOptional(ctx context.Context, sc Scope, ids []string) (map[string]string, error) {
	saved := make(map[string]string, len(ids))
	for _, id := range ids {
		t, err := sc.Row(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		saved[id] = t
	}
	return saved, nil
}

// restoreResponseOptional puts back any optional BWL and acquisition run rows
// that MeasureResponse changed (restoring acq.run last after all other rows).
// TRLC-LINKS: REQ-BRD-015
func restoreResponseOptional(ctx context.Context, sc Scope, saved map[string]string) {
	for _, id := range []string{"ch1.bwl", "ch2.bwl"} {
		if t, ok := saved[id]; ok && !strings.EqualFold(t, "Off") {
			_ = sc.SetRow(ctx, id, t)
		}
	}
	if t, ok := saved[rowAcqRun]; ok && !strings.EqualFold(t, "Run") {
		_ = sc.SetRow(ctx, rowAcqRun, t)
	}
}

// streamAndFitResponse collects ResponseRecords full-rate records one by one,
// handling transitional sample-rate or length switches and mid-run discards,
// accumulating each record into f and dropping it immediately.
// TRLC-LINKS: REQ-BRD-015
func streamAndFitResponse(ctx context.Context, sc Scope, ch int, lastSeq uint64, curSampleS float64, maxN int, report Report) (analog.ChannelResponse, error) {
	nRec := max(ResponseRecords, 1)
	f, err := newResponseFitter(analog.ResponseDfHz, nRec)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	discards, reported := 0, -1
	for f.collected() < nRec {
		if err := ctx.Err(); err != nil {
			return analog.ChannelResponse{}, err
		}
		if got := f.collected(); got != reported {
			reported = got
			report.tell(fmt.Sprintf("Response calibration: CH%d (%d/%d)", ch, got+1, nRec), float64(got)/float64(nRec))
		}
		rec, err := sc.RawRecord(ctx, ch-1, lastSeq)
		if err != nil {
			return analog.ChannelResponse{}, err
		}
		lastSeq = rec.Seq
		if !rawRecordOK(rec, respMinSamples) {
			discards++
			if discards > ResponseMaxDiscards {
				return analog.ChannelResponse{}, rejectedRecordError(rec)
			}
			continue
		}
		got := f.collected()
		sameRate := sameSampleInterval(rec.SampleS, curSampleS)
		if got == 0 && (!sameRate || len(rec.Samples) > maxN) {
			curSampleS, maxN = rec.SampleS, len(rec.Samples)
			sameRate = true
		}
		// A faster sample rate or a >2x jump in record length indicates
		// earlier frames were still draining from pre-change settings.
		if got > 0 && (!sameRate || len(rec.Samples) > 2*f.minN) {
			switchNew := (!sameRate && rec.SampleS < curSampleS) || len(rec.Samples) > 2*f.minN
			switch {
			case switchNew && discards+got <= ResponseMaxDiscards:
				discards += got
				f.reset()
				curSampleS, maxN, reported = rec.SampleS, len(rec.Samples), -1
			case discards+1 <= ResponseMaxDiscards:
				discards++
				continue
			case !sameRate:
				return analog.ChannelResponse{}, errors.New("the sample rate changed during capture. Nothing was changed")
			default:
				return analog.ChannelResponse{}, rejectedRecordError(rec)
			}
		}
		if len(rec.Samples) < max(respMinSamples, maxN/2) {
			discards++
			if discards > ResponseMaxDiscards {
				return analog.ChannelResponse{}, rejectedRecordError(rec)
			}
			continue
		}
		maxN = max(maxN, len(rec.Samples))
		if err := f.add(ctx, rec); err != nil {
			if ctx.Err() != nil {
				return analog.ChannelResponse{}, err
			}
			return analog.ChannelResponse{}, fmt.Errorf("%w. Nothing was changed", err)
		}
		if f.drifted*5 > nRec {
			return analog.ChannelResponse{}, errors.New("no steady square found: fundamental frequency is not steady across records. Nothing was changed")
		}
	}
	res, err := f.finish(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return analog.ChannelResponse{}, err
		}
		return analog.ChannelResponse{}, fmt.Errorf("%w. Nothing was changed", err)
	}
	return res, nil
}

// MeasureResponse measures channel ch's (1 or 2) magnitude response (front end
// and probe together) from a fast-edged square wave (0.5 to 5 MHz, about 50 %
// duty) fed to that input. It starts acquisition if stopped, disables the 20 MHz
// bandwidth limit, turns the other channel off so the scope samples at its full
// rate, sets a time/div that yields tens of thousands of samples at full rate,
// streams ResponseRecords raw records through the harmonic-comb fitter and
// returns u with channel ch's response updated. The settings are saved before
// and restored after.
// TRLC-LINKS: REQ-BRD-015
func MeasureResponse(ctx context.Context, sc Scope, u *analog.UserCal, ch int, comment string, report Report) (*analog.UserCal, analog.ChannelResponse, error) {
	if ch != 1 && ch != 2 {
		return nil, analog.ChannelResponse{}, fmt.Errorf("channel %d: want 1 or 2", ch)
	}
	saved, err := save(ctx, sc)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	optSaved, err := saveOptional(ctx, sc, responseOptionalRows)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	defer func() {
		rctx := context.WithoutCancel(ctx)
		_ = restore(rctx, sc, saved)
		restoreResponseOptional(rctx, sc, optSaved)
	}()
	probe, err := parseProbe(saved[fmt.Sprintf("ch%d.probe", ch)])
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	if v, ok := optSaved[rowAcqRun]; ok && !strings.EqualFold(v, "Run") {
		if err := sc.SetRow(ctx, rowAcqRun, "Run"); err != nil {
			return nil, analog.ChannelResponse{}, err
		}
	}
	other := 3 - ch
	for _, set := range [][2]string{
		{fmt.Sprintf("ch%d.on", ch), "On"},
		{fmt.Sprintf("ch%d.on", other), "Off"},
		{"acq.mode", "Normal"},
		{"trig.type", "Edge"},
		{"trig.edge", fmt.Sprintf("C%d Rise", ch)},
		{"trig.mode", "Auto"},
	} {
		if err := sc.SetRow(ctx, set[0], set[1]); err != nil {
			return nil, analog.ChannelResponse{}, err
		}
	}
	bwlID := fmt.Sprintf("ch%d.bwl", ch)
	if v, ok := optSaved[bwlID]; ok && !strings.EqualFold(v, "Off") {
		if err := sc.SetRow(ctx, bwlID, "Off"); err != nil {
			return nil, analog.ChannelResponse{}, err
		}
	}
	if err := sc.SetValue(ctx, "time.tdiv", ResponseTdiv); err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	if ender, ok := sc.(interface{ EndRawLease(context.Context) error }); ok {
		defer func() { _ = ender.EndRawLease(context.WithoutCancel(ctx)) }()
	}
	report.tell(fmt.Sprintf("Response calibration: CH%d, settling", ch), 0)
	if ResponseSettle > 0 {
		select {
		case <-ctx.Done():
			return nil, analog.ChannelResponse{}, ctx.Err()
		case <-time.After(ResponseSettle):
		}
	}
	lastSeq, sampleS, settledN, err := waitForFullRate(ctx, sc, ch)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	res, err := streamAndFitResponse(ctx, sc, ch, lastSeq, sampleS, settledN, report)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	res.Ch = ch
	res.Probe = probe
	res.Comment = comment
	u, err = u.WithResponse(res)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	report.tell("Response calibration: done", 1)
	return u, res, nil
}

// ResponseSummary is a response measurement's result as the screen shows it.
// TRLC-LINKS: REQ-BRD-015
func ResponseSummary(r analog.ChannelResponse) string {
	topMHz := float64(max(len(r.H)-1, 0)) * r.DfHz / 1e6
	peak := 0.0
	peakMHz := 0.0
	for i, v := range r.H {
		if v > peak {
			peak = v
			peakMHz = float64(i) * r.DfHz / 1e6
		}
	}
	f3 := "none in table"
	if r.F3Hz > 0 {
		f3 = fmt.Sprintf("%.1f MHz", r.F3Hz/1e6)
	}
	return fmt.Sprintf("Response calibration done: CH%d (%gx probe)\nsource %.3f MHz, %d points 0..%.0f MHz (%.0f MHz step)\n-3 dB: %s, peak %+.2f dB at %.0f MHz",
		r.Ch, r.Probe, r.SourceHz/1e6, len(r.H), topMHz, r.DfHz/1e6, f3, 20*math.Log10(math.Max(peak, 1e-9)), peakMHz)
}

// TRLC-LINKS: REQ-BRD-015
func (s *Service) response(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var ch int
	switch q.Get("ch") {
	case "1":
		ch = 1
	case "2":
		ch = 2
	default:
		fail(w, http.StatusBadRequest, errors.New("ch: 1 or 2"))
		return
	}
	if !s.mu.TryLock() {
		fail(w, http.StatusConflict, errRunning)
		return
	}
	defer s.mu.Unlock()
	defer s.failed("Response calibration stopped\n", func() {})
	u, res, err := MeasureResponse(r.Context(), s.Scope, s.Front.UserCal(), ch, q.Get("comment"), s.report)
	if err != nil {
		s.finish("Response calibration stopped\n" + stopped(err))
		fail(w, http.StatusConflict, err)
		return
	}
	if err := s.commit(u); err != nil {
		s.finish("")
		fail(w, http.StatusInternalServerError, err)
		return
	}
	summary := ResponseSummary(res)
	s.finish(summary)
	reply(w, http.StatusOK, map[string]any{"response": res, "summary": summary, userCalKey: s.Front.UserCal()})
}
