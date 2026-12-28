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
	ResponseRecords      = 60                     // records averaged for the harmonic comb
	ResponseTdiv         = 5e-6                   // time/div giving tens of thousands of full-rate samples
	ResponseSettle       = 500 * time.Millisecond // wait after changing timebase, channels and trigger
	ResponseFullRateWait = 6 * time.Second        // wait for the first full-rate record after changing settings
	ResponseMaxDiscards  = 10                     // non-full-rate or short records discarded during collection
)

const (
	respMinF0Hz      = 0.4e6 // lowest accepted fundamental, Hz
	respMaxF0Hz      = 6.0e6 // highest accepted fundamental, Hz
	respMinDivPP     = 2.0   // minimum square amplitude, divisions peak-to-peak
	respCodesPerDiv  = 25.0  // 8-bit display codes per vertical division
	respClipLo       = 0.5   // converter low rail (8-bit code 0)
	respClipHi       = 254.5 // converter high rail (8-bit code 255)
	respMaxEvenRatio = 0.05  // maximum 2nd or 4th harmonic relative to fundamental
	respMinSNR       = 4.0   // minimum signal-to-floor ratio to keep an odd harmonic
	respWeightCap    = 20.0  // cap on signal-to-floor weight when resampling
	respWinNarrowHz  = 3e6   // local-mean half-window when well-populated, Hz
	respMaxBridgeHz  = 12e6  // maximum frequency gap bridged by linear interpolation for dense combs, Hz
	respMaxGridHz    = 200e6 // highest grid frequency stored, Hz
	respMinCycles    = 4.0   // minimum cycles per record to separate harmonics cleanly
	respMinSamples   = 1024  // fewest samples in one usable raw record
)

// keptHarmonic is one odd harmonic kept above the noise floor.
type keptHarmonic struct {
	freq   float64
	h      float64
	weight float64
}

// FitResponse fits a channel's magnitude response on the dfHz grid (0 uses
// analog.ResponseDfHz, 4 MHz) from full-rate raw records of a ~50 % duty
// square wave (0.5 to 5 MHz) using the harmonic-comb method.
// TRLC-LINKS: REQ-BRD-015
func FitResponse(records []RawRecord, dfHz float64) (analog.ChannelResponse, error) {
	if dfHz == 0 {
		dfHz = analog.ResponseDfHz
	}
	if math.IsNaN(dfHz) || math.IsInf(dfHz, 0) || dfHz < analog.ResponseMinDfHz || dfHz > analog.ResponseMaxDfHz {
		return analog.ChannelResponse{}, fmt.Errorf("grid step %g Hz is outside %g to %g Hz", dfHz, analog.ResponseMinDfHz, analog.ResponseMaxDfHz)
	}
	sampleS, minN, err := validateRawRecords(records)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	windowed, cg, f0s, err := windowAndFindF0(records, sampleS)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	f0, err := refineFundamental(windowed, cg, f0s, sampleS, minN)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	kept, err := measureComb(windowed, cg, f0, sampleS, dfHz)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	h, err := resampleComb(kept, dfHz, f0)
	if err != nil {
		return analog.ChannelResponse{}, err
	}
	return analog.ChannelResponse{
		DfHz:     dfHz,
		H:        h,
		F3Hz:     responseF3Hz(h, dfHz),
		SourceHz: f0,
	}, nil
}

// validateRawRecords checks that every record is full-rate, unclipped, shares
// one positive sample interval and has enough samples.
// TRLC-LINKS: REQ-BRD-015
func validateRawRecords(records []RawRecord) (sampleS float64, minN int, err error) {
	if len(records) == 0 {
		return 0, 0, errors.New("no records to measure")
	}
	for i, r := range records {
		if !r.FullRate {
			return 0, 0, errors.New("the record is not at the full sample rate")
		}
		if math.IsNaN(r.SampleS) || math.IsInf(r.SampleS, 0) || r.SampleS <= 0 {
			return 0, 0, fmt.Errorf("record %d has invalid sample interval %g s", i+1, r.SampleS)
		}
		if i == 0 {
			sampleS, minN = r.SampleS, len(r.Samples)
		} else {
			if math.Abs(r.SampleS-sampleS) > 1e-3*sampleS {
				return 0, 0, errors.New("the sample rate changed during capture")
			}
			minN = min(minN, len(r.Samples))
		}
		if len(r.Samples) < respMinSamples {
			return 0, 0, fmt.Errorf("record %d has only %d samples", i+1, len(r.Samples))
		}
		for _, v := range r.Samples {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return 0, 0, errors.New("record holds non-finite samples")
			}
			if v <= respClipLo || v >= respClipHi {
				return 0, 0, errors.New("the trace clips: increase V/div or adjust offset so the square stays on screen")
			}
		}
	}
	return sampleS, minN, nil
}

// windowAndFindF0 removes each record's mean, applies a periodic Hann window,
// and estimates each record's fundamental frequency from the FFT peak with
// parabolic interpolation.
// TRLC-LINKS: REQ-BRD-015
func windowAndFindF0(records []RawRecord, sampleS float64) (windowed [][]float64, cg, f0s []float64, err error) {
	windowed = make([][]float64, len(records))
	cg = make([]float64, len(records))
	f0s = make([]float64, len(records))
	var (
		win    []float64
		winSum float64
		re, im []float64
	)
	for i, r := range records {
		n := len(r.Samples)
		if len(win) != n {
			win, winSum = hannWindow(n)
		}
		var sum float64
		for _, v := range r.Samples {
			sum += v
		}
		mean := sum / float64(n)
		xw := make([]float64, n)
		for j, v := range r.Samples {
			xw[j] = (v - mean) * win[j]
		}
		windowed[i], cg[i] = xw, winSum
		m := nextPow2(n)
		if len(re) != m {
			re, im = make([]float64, m), make([]float64, m)
		}
		f0, ok := fftPeakF0(xw, sampleS, re, im)
		if !ok {
			return nil, nil, nil, errors.New("no steady square found: input is silent")
		}
		f0s[i] = f0
	}
	return windowed, cg, f0s, nil
}

// refineFundamental takes the median of per-record fundamental estimates,
// checks its range and steadiness across records, and removes FFT bin-parabola
// bias via exact single-bin DFT peak refinement so high harmonics stay centered.
// TRLC-LINKS: REQ-BRD-015
func refineFundamental(windowed [][]float64, cg, f0s []float64, sampleS float64, minN int) (float64, error) {
	sorted := slices.Clone(f0s)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	f0 := sorted[mid]
	if len(sorted)%2 == 0 {
		f0 = 0.5 * (sorted[mid-1] + sorted[mid])
	}
	if f0 < respMinF0Hz || f0 > respMaxF0Hz {
		return 0, fmt.Errorf("no steady square found: fundamental %.3g MHz is outside %.1f to %.0f MHz", f0/1e6, respMinF0Hz/1e6, respMaxF0Hz/1e6)
	}
	if len(f0s) >= 4 {
		closeCount := 0
		for _, f := range f0s {
			if math.Abs(f-f0) <= 0.02*f0 {
				closeCount++
			}
		}
		if closeCount*5 < len(f0s)*4 {
			return 0, errors.New("no steady square found: fundamental frequency is not steady across records")
		}
	}
	span := float64(minN) * sampleS
	if f0*span < respMinCycles {
		return 0, errors.New("record is too short for the square frequency")
	}
	// Polish f0 with three narrowing parabolic steps on the exact DFT power
	// summed across records so even the 400th harmonic has negligible leakage.
	for _, frac := range [3]float64{0.2, 0.04, 0.005} {
		step := frac / span
		pLo := meanNormPower(windowed, cg, f0-step, sampleS)
		pMid := meanNormPower(windowed, cg, f0, sampleS)
		pHi := meanNormPower(windowed, cg, f0+step, sampleS)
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
	return f0, nil
}

// measureComb evaluates the odd harmonics and their inter-harmonic noise floors
// across records, checks amplitude and 50 % duty via harmonics 2 and 4, and
// returns the kept odd harmonics with their normalized response H(m·f0).
// TRLC-LINKS: REQ-BRD-015
func measureComb(windowed [][]float64, cg []float64, f0, sampleS, dfHz float64) ([]keptHarmonic, error) {
	nyquist := 0.5 / sampleS
	if 4.5*f0 >= nyquist {
		return nil, errors.New("the sample rate is too low for this square frequency")
	}
	a1, floor1 := harmonicAmpAndFloor(windowed, cg, 1, f0, sampleS)
	if a1 <= 0 || a1 < respMinSNR*floor1 {
		return nil, errors.New("no steady square found: fundamental is not above the noise floor")
	}
	vppCodes := (math.Pi / 2) * a1
	if vppCodes < respMinDivPP*respCodesPerDiv {
		return nil, fmt.Errorf("no steady square found: amplitude is %.2f divisions peak to peak, need at least %.0f divisions", vppCodes/respCodesPerDiv, respMinDivPP)
	}
	a2, _ := harmonicAmpAndFloor(windowed, cg, 2, f0, sampleS)
	a4, _ := harmonicAmpAndFloor(windowed, cg, 4, f0, sampleS)
	if a2 > respMaxEvenRatio*a1 || a4 > respMaxEvenRatio*a1 {
		return nil, fmt.Errorf("not a 50 %% duty square wave: even harmonics are %.1f %% (2nd) and %.1f %% (4th) of the fundamental (limit 5 %%)", 100*a2/a1, 100*a4/a1)
	}
	maxGrid := math.Min(respMaxGridHz, float64(analog.ResponseMaxPoints-1)*dfHz)
	evalMax := maxGrid + math.Max(respWinNarrowHz, 2*f0)
	kept := []keptHarmonic{{freq: f0, h: 1, weight: snrWeight(a1, floor1)}}
	for m := 3; ; m += 2 {
		freq := float64(m) * f0
		if freq > evalMax || (float64(m)+0.5)*f0 >= nyquist {
			break
		}
		am, fl := harmonicAmpAndFloor(windowed, cg, m, f0, sampleS)
		if am > 0 && am >= respMinSNR*fl {
			kept = append(kept, keptHarmonic{
				freq:   freq,
				h:      (am * float64(m)) / a1,
				weight: snrWeight(am, fl),
			})
		}
	}
	return kept, nil
}

// harmonicAmpAndFloor returns the noise-subtracted single-sided amplitude A_m
// and noise floor at harmonic m, averaged in power over all records.
// TRLC-LINKS: REQ-BRD-015
func harmonicAmpAndFloor(windowed [][]float64, cg []float64, m int, f0, sampleS float64) (amp, floor float64) {
	sigP := meanNormPower(windowed, cg, float64(m)*f0, sampleS)
	noiseP := meanNormPower(windowed, cg, (float64(m)+0.5)*f0, sampleS)
	floor = math.Sqrt(math.Max(0, noiseP))
	amp = math.Sqrt(math.Max(0, sigP-noiseP))
	return amp, floor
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
// or at least three of them, and linear interpolation in frequency between
// the nearest kept harmonics below and above (with h=1 at 0 Hz as the lower
// anchor) otherwise, up to the highest grid frequency that still has kept
// harmonics on both sides (at most 200 MHz).
// TRLC-LINKS: REQ-BRD-015
func resampleComb(kept []keptHarmonic, dfHz, f0 float64) ([]float64, error) {
	if len(kept) < 2 {
		return nil, fmt.Errorf("measured response has fewer than %d points: not enough level at high frequency", analog.ResponseMinPoints)
	}
	maxGrid := math.Min(respMaxGridHz, float64(analog.ResponseMaxPoints-1)*dfHz)
	maxKept := kept[len(kept)-1].freq
	kMax := 0
	for k := 1; float64(k)*dfHz <= maxGrid; k++ {
		fg := float64(k) * dfHz
		if fg <= maxKept {
			kMax = k
		}
	}
	h := make([]float64, 0, kMax+1)
	h = append(h, 1.0)
	maxBridge := math.Max(respMaxBridgeHz, 4*f0)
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
// of fg, kept only when the window holds harmonics on both sides of fg or at
// least three of them so sparse combs interpolate instead of stepping.
// TRLC-LINKS: REQ-BRD-015
func localWeightedMean(kept []keptHarmonic, fg, halfWin float64) (float64, bool) {
	var (
		sumWH, sumW        float64
		count              int
		hasBelow, hasAbove bool
	)
	for _, kh := range kept {
		if math.Abs(kh.freq-fg) <= halfWin {
			sumWH += kh.weight * kh.h
			sumW += kh.weight
			count++
			switch {
			case kh.freq < fg:
				hasBelow = true
			case kh.freq > fg:
				hasAbove = true
			}
		}
	}
	if sumW == 0 || (count < 3 && !(hasBelow && hasAbove)) {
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

// meanNormPower is the mean over records of the single-sided peak amplitude
// squared at freq Hz: mean_r ((2/cg_r)·|X_r(freq)|)^2.
// TRLC-LINKS: REQ-BRD-015
func meanNormPower(windowed [][]float64, cg []float64, freq, sampleS float64) float64 {
	w := 2 * math.Pi * freq * sampleS
	var total float64
	for i, xw := range windowed {
		scale := 2 / cg[i]
		total += scale * scale * dftMag2(xw, w)
	}
	return total / float64(len(windowed))
}

// dftMag2 returns |sum_{n=0}^{N-1} x[n]·exp(-j·w·n)|^2 using Reinsch's
// modified Goertzel recurrence (accurate across the whole [0, pi] band).
// TRLC-LINKS: REQ-BRD-015
func dftMag2(x []float64, w float64) float64 {
	sinW, cosW := math.Sincos(w)
	var s, u float64
	if w <= math.Pi/2 {
		sh := math.Sin(0.5 * w)
		lambda := 4 * sh * sh
		for _, v := range x {
			u = v + u - lambda*s
			s += u
		}
		re := s*(0.5*lambda) + cosW*u
		im := sinW * (s - u)
		return re*re + im*im
	}
	ch := math.Cos(0.5 * w)
	mu := 4 * ch * ch
	for _, v := range x {
		u = v - u + mu*s
		s = u - s
	}
	re := s*(0.5*mu) - cosW*u
	im := sinW * (u - s)
	return re*re + im*im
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

// noFullRateError describes what the scope gave when no full-rate record
// with enough samples arrived within ResponseFullRateWait.
// TRLC-LINKS: REQ-BRD-015
func noFullRateError(rec RawRecord) error {
	iv := formatSampleInterval(rec.SampleS)
	if rec.FullRate && len(rec.Samples) < respMinSamples {
		return fmt.Errorf("no full-rate record arrived with enough samples (scope gave %s sample interval, %d samples): one channel at the full rate is needed. Nothing was changed", iv, len(rec.Samples))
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

// waitForFullRate discards stale or short records after the settings change
// until one arrives at the full sample rate with enough samples (for up to
// ResponseFullRateWait), returning its sequence number to seed collection.
// TRLC-LINKS: REQ-BRD-015
func waitForFullRate(ctx context.Context, sc Scope, ch int) (uint64, error) {
	deadline := time.Now().Add(ResponseFullRateWait)
	var lastSeq uint64
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		t0 := time.Now()
		rec, err := sc.RawRecord(ctx, ch-1, lastSeq)
		if err != nil {
			return 0, err
		}
		lastSeq = rec.Seq
		if rawRecordOK(rec, respMinSamples) {
			return lastSeq, nil
		}
		if !time.Now().Before(deadline) {
			return 0, noFullRateError(rec)
		}
		if pad := min(10*time.Millisecond-time.Since(t0), time.Until(deadline)); pad > 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(pad):
			}
		}
	}
}

// collectRawRecords gathers ResponseRecords full-rate records for channel ch,
// discarding up to ResponseMaxDiscards non-full-rate or far-too-short records
// along the way.
// TRLC-LINKS: REQ-BRD-015
func collectRawRecords(ctx context.Context, sc Scope, ch int, lastSeq uint64, report Report) ([]RawRecord, error) {
	nRec := max(ResponseRecords, 1)
	recs := make([]RawRecord, 0, nRec)
	discards, maxN, reported := 0, 0, -1
	for len(recs) < nRec {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(recs) != reported {
			reported = len(recs)
			report.tell(fmt.Sprintf("Response calibration: CH%d (%d/%d)", ch, len(recs)+1, nRec), float64(len(recs))/float64(nRec))
		}
		rec, err := sc.RawRecord(ctx, ch-1, lastSeq)
		if err != nil {
			return nil, err
		}
		lastSeq = rec.Seq
		minN := max(respMinSamples, maxN/2)
		if !rawRecordOK(rec, minN) {
			discards++
			if discards > ResponseMaxDiscards {
				return nil, rejectedRecordError(rec)
			}
			continue
		}
		maxN = max(maxN, len(rec.Samples))
		recs = append(recs, rec)
	}
	return recs, nil
}

// MeasureResponse measures channel ch's (1 or 2) magnitude response (front end
// and probe together) from a fast-edged square wave (0.5 to 5 MHz, about 50 %
// duty) fed to that input. It turns the other channel off so the scope samples
// at its full rate, sets a time/div that yields tens of thousands of samples
// at full rate, takes ResponseRecords raw records, fits the harmonic comb and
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
	defer func() { _ = restore(context.WithoutCancel(ctx), sc, saved) }()
	probe, err := parseProbe(saved[fmt.Sprintf("ch%d.probe", ch)])
	if err != nil {
		return nil, analog.ChannelResponse{}, err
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
	lastSeq, err := waitForFullRate(ctx, sc, ch)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	recs, err := collectRawRecords(ctx, sc, ch, lastSeq, report)
	if err != nil {
		return nil, analog.ChannelResponse{}, err
	}
	res, err := FitResponse(recs, analog.ResponseDfHz)
	if err != nil {
		return nil, analog.ChannelResponse{}, fmt.Errorf("%w. Nothing was changed", err)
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
