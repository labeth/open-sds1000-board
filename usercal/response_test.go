// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package usercal

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labeth/open-sds1000-board/analog"
)

// synthSquareRecords builds count records of n samples at sampleS of a square
// wave of frequency f0, duty cycle duty (0.5 = symmetric), peak-to-peak height
// vppCodes centered at center, passed through magnitude response resp(f), with
// independent Gaussian noise noiseStd and optional rail clipping to [0, 255].
func synthSquareRecords(count, n int, sampleS, f0, duty, vppCodes, center, noiseStd float64, clip bool, resp func(float64) float64) []RawRecord {
	rng := rand.New(rand.NewPCG(42, 1337))
	nyquist := 0.5 / sampleS
	type harm struct {
		w   float64
		amp float64
		m   int
	}
	var harms []harm
	for m := 1; ; m++ {
		f := float64(m) * f0
		if f >= nyquist*0.98 {
			break
		}
		// Fourier coefficient of a unit-height [0,1] pulse of duty d:
		// c_m = (2 / (pi*m)) * sin(pi*m*d). Scaled to vppCodes:
		s := math.Sin(math.Pi * float64(m) * duty)
		if math.Abs(s) < 1e-12 {
			continue
		}
		amp := (2 * vppCodes / (math.Pi * float64(m))) * s * resp(f)
		harms = append(harms, harm{w: 2 * math.Pi * f * sampleS, amp: amp, m: m})
	}
	recs := make([]RawRecord, count)
	for r := range count {
		phi0 := rng.Float64() * 2 * math.Pi
		samples := make([]float64, n)
		for i := range samples {
			samples[i] = center + rng.NormFloat64()*noiseStd
		}
		for _, hm := range harms {
			// Complex phasor recurrence: fast and exact to ~1e-12 over 16k samples.
			sinD, cosD := math.Sincos(hm.w)
			sinP, cosP := math.Sincos(float64(hm.m) * phi0)
			amp := hm.amp
			for i := range n {
				samples[i] += amp * cosP
				cosP, sinP = cosP*cosD-sinP*sinD, sinP*cosD+cosP*sinD
			}
		}
		if clip {
			for i, v := range samples {
				samples[i] = math.Max(0, math.Min(255, v))
			}
		}
		recs[r] = RawRecord{Seq: uint64(r + 1), Samples: samples, SampleS: sampleS, FullRate: true}
	}
	return recs
}

// Reinsch's single-bin DFT matches direct sine/cosine summation across low,
// mid and near-Nyquist frequencies.
// TRLC-LINKS: REQ-BRD-015
func TestDFTMag2MatchesDirect(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 9))
	x := make([]float64, 4096)
	for i := range x {
		x[i] = rng.NormFloat64()
	}
	for _, w := range []float64{0.002, 0.05, 0.7, math.Pi / 2, 2.3, math.Pi - 0.01} {
		var re, im float64
		for n, v := range x {
			s, c := math.Sincos(w * float64(n))
			re += v * c
			im -= v * s
		}
		want := re*re + im*im
		got := dftMag2(x, w)
		if math.Abs(got-want) > 1e-9*math.Max(1, want) {
			t.Errorf("w=%g: dftMag2=%g, want %g", w, got, want)
		}
	}
}

// An ideal 50 % square through a 2-pole low-pass with noise comes back within
// 0.5 dB up to where the harmonics stay 4x above the noise floor, and f3_hz
// matches the true -3 dB frequency.
// TRLC-LINKS: REQ-BRD-015
func TestFitResponseTwoPoleLowPass(t *testing.T) {
	const (
		sampleS  = 1e-9 // 1 GS/s
		n        = 16384
		count    = 60
		f0       = 1.037e6 // non-integer FFT bin
		fc       = 100e6   // two identical real poles: |H(f)| = 1 / (1 + (f/fc)^2)
		vpp      = 150.0   // 6 divisions
		noiseStd = 1.0
	)
	resp := func(f float64) float64 {
		u := f / fc
		return 1.0 / (1.0 + u*u)
	}
	recs := synthSquareRecords(count, n, sampleS, f0, 0.5, vpp, 128, noiseStd, false, resp)
	got, err := FitResponse(recs, analog.ResponseDfHz)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.SourceHz-f0) > 50 {
		t.Errorf("SourceHz = %.1f Hz, want %.1f Hz", got.SourceHz, f0)
	}
	if len(got.H) < 25 {
		t.Fatalf("only %d points recovered, expected at least 25", len(got.H))
	}
	if got.H[0] != 1 {
		t.Errorf("H[0] = %g, want 1", got.H[0])
	}
	// Check every recovered point against the true response (relative to f0)
	// and verify we reached at least the frequency where SNR >= 4x floor.
	for i, h := range got.H {
		f := float64(i) * got.DfHz
		want := resp(f) / resp(f0)
		if i == 0 {
			want = 1
		}
		errDB := math.Abs(20 * math.Log10(h/want))
		if errDB > 0.5 {
			t.Errorf("at %.0f MHz: got %.4f, want %.4f (%.2f dB > 0.5 dB)", f/1e6, h, want, errDB)
		}
	}
	// True -3 dB of 1/(1+(f/fc)^2) is fc * sqrt(sqrt(2)-1) ≈ 64.36 MHz.
	wantF3 := fc * math.Sqrt(math.Sqrt2-1)
	if math.Abs(got.F3Hz-wantF3) > 2e6 {
		t.Errorf("F3Hz = %.2f MHz, want ~%.2f MHz", got.F3Hz/1e6, wantF3/1e6)
	}
	// Expected noise floor per bin: sigma * sqrt(6/N). Verify table reaches
	// all grid points where the true harmonic amplitude is comfortably >= 4.5x floor.
	floor := noiseStd * math.Sqrt(6.0/float64(n))
	topRecovered := float64(len(got.H)-1) * got.DfHz
	for f := got.DfHz; f <= 200e6; f += got.DfHz {
		m := f / f0
		expectedAmp := (2 * vpp / (math.Pi * m)) * resp(f)
		if expectedAmp > 5.0*floor && f > topRecovered {
			t.Errorf("stopped at %.0f MHz while %.0f MHz has expected SNR %.1f", topRecovered/1e6, f/1e6, expectedAmp/floor)
			break
		}
	}
}

// An ideal 50 % square through a non-monotone probe response (+3.5 dB peak at
// 52 MHz and a dip at 84 MHz) with noise comes back within 0.5 dB across the
// band where harmonics stay 4x above the floor.
// TRLC-LINKS: REQ-BRD-015
func TestFitResponsePeakedAndDipped(t *testing.T) {
	const (
		sampleS  = 1e-9 // 1 GS/s
		n        = 16384
		count    = 60
		f0       = 1.25e6
		vpp      = 140.0
		noiseStd = 0.6
	)
	// Smooth analytic model matching a ground-lead resonance:
	//   0 Hz: 1.00, 52 MHz: +3.5 dB (~1.496), 84 MHz: ~-6.5 dB dip (~0.475),
	//   gradual roll-off beyond 120 MHz.
	resp := func(f float64) float64 {
		// Base 2-pole rolloff
		base := 1.0 / (1.0 + math.Pow(f/125e6, 2))
		// +3.5 dB peak centered at 52 MHz
		peak := 0.65 * math.Exp(-0.5*math.Pow((f-52e6)/12e6, 2))
		// Dip centered at 84 MHz
		dip := 0.48 * math.Exp(-0.5*math.Pow((f-84e6)/11e6, 2))
		return (base + peak) * (1.0 - dip)
	}
	// Normalize so resp(0) == 1 exactly.
	r0 := resp(0)
	normResp := func(f float64) float64 { return resp(f) / r0 }
	// Sanity-check test response shape itself (+3.5 dB at 52 MHz, dip at 84 MHz).
	if pkDB := 20 * math.Log10(normResp(52e6)); pkDB < 3.0 || pkDB > 4.0 {
		t.Fatalf("test curve 52 MHz peak is %.2f dB", pkDB)
	}
	if dipDB := 20 * math.Log10(normResp(84e6)); dipDB > -5.5 {
		t.Fatalf("test curve 84 MHz dip is %.2f dB", dipDB)
	}

	recs := synthSquareRecords(count, n, sampleS, f0, 0.5, vpp, 128, noiseStd, false, normResp)
	got, err := FitResponse(recs, analog.ResponseDfHz)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.H) < 40 {
		t.Fatalf("only %d points recovered, expected >= 40", len(got.H))
	}
	for i, h := range got.H {
		f := float64(i) * got.DfHz
		want := normResp(f) / normResp(f0)
		if i == 0 {
			want = 1
		}
		errDB := math.Abs(20 * math.Log10(h/want))
		if errDB > 0.5 {
			t.Errorf("at %.0f MHz: got %.4f, want %.4f (%.2f dB > 0.5 dB)", f/1e6, h, want, errDB)
		}
	}
	// Verify the peak near 52 MHz (index 13) and dip near 84 MHz (index 21) are reproduced.
	if got52 := 20 * math.Log10(got.H[13]); got52 < 3.0 || got52 > 4.0 {
		t.Errorf("52 MHz peak = %.2f dB, want ~+3.5 dB", got52)
	}
	if got84 := 20 * math.Log10(got.H[21]); got84 > -5.5 {
		t.Errorf("84 MHz dip = %.2f dB, want < -5.5 dB", got84)
	}
	if got.F3Hz < 60e6 || got.F3Hz > 80e6 {
		t.Errorf("F3Hz = %.2f MHz, expected between 60 and 80 MHz", got.F3Hz/1e6)
	}
}

// Higher fundamental frequencies up to 5 MHz (where odd harmonics are 10 MHz
// apart and are linearly interpolated between harmonics) still recover accurately.
// TRLC-LINKS: REQ-BRD-015
func TestFitResponseFiveMHzFallbackWindow(t *testing.T) {
	const (
		sampleS  = 1e-9
		n        = 16384
		count    = 30
		f0       = 5.0e6
		fc       = 120e6
		vpp      = 150.0
		noiseStd = 0.5
	)
	resp := func(f float64) float64 {
		u := f / fc
		return 1.0 / (1.0 + u*u)
	}
	recs := synthSquareRecords(count, n, sampleS, f0, 0.5, vpp, 128, noiseStd, false, resp)
	got, err := FitResponse(recs, analog.ResponseDfHz)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.H) != 51 { // 0..200 MHz in 4 MHz steps
		t.Fatalf("got %d points, want 51 (0..200 MHz)", len(got.H))
	}
	for i, h := range got.H {
		f := float64(i) * got.DfHz
		want := resp(f) / resp(f0)
		if i == 0 {
			want = 1
		}
		if errDB := math.Abs(20 * math.Log10(h/want)); errDB > 0.5 {
			t.Errorf("at %.0f MHz: got %.4f, want %.4f (%.2f dB > 0.5 dB)", f/1e6, h, want, errDB)
		}
	}
}

// Records captured at 250 MS/s (DL+ full rate at 5 us/div, 13,012 samples)
// also recover the response within 0.5 dB up to near the 125 MHz Nyquist limit.
// TRLC-LINKS: REQ-BRD-015
func TestFitResponse250MSps(t *testing.T) {
	const (
		sampleS  = 4e-9 // 250 MS/s
		n        = 13012
		count    = 30
		f0       = 1.0e6
		fc       = 70e6
		vpp      = 150.0
		noiseStd = 0.6
	)
	resp := func(f float64) float64 {
		u := f / fc
		return 1.0 / (1.0 + u*u)
	}
	recs := synthSquareRecords(count, n, sampleS, f0, 0.5, vpp, 128, noiseStd, false, resp)
	got, err := FitResponse(recs, analog.ResponseDfHz)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.H) < 25 || len(got.H) > 32 {
		t.Fatalf("got %d points at 250 MS/s, expected 25..32", len(got.H))
	}
	for i, h := range got.H {
		f := float64(i) * got.DfHz
		want := resp(f) / resp(f0)
		if i == 0 {
			want = 1
		}
		if errDB := math.Abs(20 * math.Log10(h/want)); errDB > 0.5 {
			t.Errorf("at %.0f MHz: got %.4f, want %.4f (%.2f dB > 0.5 dB)", f/1e6, h, want, errDB)
		}
	}
}

// Faulty inputs are refused with a plain error: 30 % duty square, pure sine,
// clipped square, silence, out-of-range frequency, low amplitude, non-full-rate
// record, and a signal too band-limited to yield 8 grid points.
// TRLC-LINKS: REQ-BRD-015
func TestFitResponseRefusals(t *testing.T) {
	flat := func(float64) float64 { return 1 }
	const (
		sampleS = 1e-9
		n       = 16384
		count   = 12
	)
	cases := []struct {
		name string
		recs []RawRecord
		want string
	}{
		{
			name: "30% duty square",
			recs: synthSquareRecords(count, n, sampleS, 1e6, 0.30, 150, 128, 0.5, false, flat),
			want: "50 %",
		},
		{
			name: "pure sine",
			recs: func() []RawRecord {
				recs := make([]RawRecord, count)
				rng := rand.New(rand.NewPCG(1, 2))
				w := 2 * math.Pi * 1e6 * sampleS
				for r := range count {
					s := make([]float64, n)
					phi := rng.Float64() * 2 * math.Pi
					for i := range n {
						s[i] = 128 + 60*math.Sin(w*float64(i)+phi) + rng.NormFloat64()*0.5
					}
					recs[r] = RawRecord{Seq: uint64(r + 1), Samples: s, SampleS: sampleS, FullRate: true}
				}
				return recs
			}(),
			want: "points",
		},
		{
			name: "clipped square",
			recs: synthSquareRecords(count, n, sampleS, 1e6, 0.5, 280, 128, 0.5, true, flat),
			want: "clips",
		},
		{
			name: "silence",
			recs: func() []RawRecord {
				recs := make([]RawRecord, count)
				rng := rand.New(rand.NewPCG(3, 4))
				for r := range count {
					s := make([]float64, n)
					for i := range n {
						s[i] = 128 + rng.NormFloat64()*0.3
					}
					recs[r] = RawRecord{Seq: uint64(r + 1), Samples: s, SampleS: sampleS, FullRate: true}
				}
				return recs
			}(),
			want: "steady square",
		},
		{
			name: "frequency too low",
			recs: synthSquareRecords(count, n, sampleS, 0.25e6, 0.5, 150, 128, 0.5, false, flat),
			want: "outside",
		},
		{
			name: "frequency too high",
			recs: synthSquareRecords(count, n, sampleS, 8e6, 0.5, 150, 128, 0.5, false, flat),
			want: "outside",
		},
		{
			name: "amplitude under 2 divisions",
			recs: synthSquareRecords(count, n, sampleS, 1e6, 0.5, 35, 128, 0.5, false, flat),
			want: "divisions",
		},
		{
			name: "not full sample rate",
			recs: func() []RawRecord {
				recs := synthSquareRecords(count, n, sampleS, 1e6, 0.5, 150, 128, 0.5, false, flat)
				recs[0].FullRate = false
				return recs
			}(),
			want: "full sample rate",
		},
		{
			name: "short table under 8 points",
			recs: synthSquareRecords(count, n, sampleS, 1e6, 0.5, 150, 128, 1.5, false, func(f float64) float64 {
				if f > 20e6 {
					return 0
				}
				return 1
			}),
			want: "points",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := FitResponse(tc.recs, analog.ResponseDfHz); err == nil {
				t.Fatalf("accepted %s: %+v", tc.name, got)
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

// POST /api/usercal/response drives the scope into one-channel full-rate mode,
// captures the comb, saves and applies the response entry, restores all
// settings, and reports progress and summary; a bad signal returns 409 without
// modifying the calibration and still restores settings.
// TRLC-LINKS: REQ-BRD-015
func TestResponseRoute(t *testing.T) {
	origRecs, origSettle, origWait := ResponseRecords, ResponseSettle, ResponseFullRateWait
	defer func() { ResponseRecords, ResponseSettle, ResponseFullRateWait = origRecs, origSettle, origWait }()
	ResponseRecords, ResponseSettle, ResponseFullRateWait = 16, 0, 40*time.Millisecond

	resp := func(f float64) float64 {
		u := f / 90e6
		return 1.0 / (1.0 + u*u)
	}
	synth := synthSquareRecords(ResponseRecords+2, 16384, 1e-9, 1e6, 0.5, 150, 128, 0.5, false, resp)

	s := newFake()
	s.rows["ch1.on"], s.rows["ch2.on"] = "On", "On"
	s.rows["ch1.probe"], s.rows["ch2.probe"] = "10x", "1x"
	s.rows["time.tdiv"] = "500us"
	s.rows["trig.type"], s.rows["trig.edge"], s.rows["trig.mode"] = "Pulse", "C2 Fall", "Normal"
	s.rows["acq.mode"] = "Average"
	// Existing zeros/gains must stay intact when response is added.
	s.fe.u, _ = (*analog.UserCal)(nil).WithGain(0, 1, 1.02)

	var idx int
	var sawActiveSetup bool
	s.rawFn = func(ch int, afterSeq uint64) (RawRecord, error) {
		if ch != 0 {
			t.Errorf("RawRecord ch = %d, want 0", ch)
		}
		if s.rows["ch1.on"] == "On" && s.rows["ch2.on"] == "Off" &&
			s.rows["acq.mode"] == "Normal" && s.rows["trig.type"] == "Edge" &&
			s.rows["trig.edge"] == "C1 Rise" && s.rows["trig.mode"] == "Auto" &&
			s.rows["time.tdiv"] != "500us" {
			sawActiveSetup = true
		}
		rec := synth[idx%len(synth)]
		idx++
		rec.Seq = afterSeq + 1
		return rec, nil
	}

	var busyTexts []string
	var busyDone []float64
	svc := &Service{
		Path:  filepath.Join(t.TempDir(), analog.UserCalFile("cml")),
		Front: s.fe,
		Scope: s,
		Apply: func(u *analog.UserCal) { s.fe.u = u },
		Busy: func(text string, done float64) {
			busyTexts = append(busyTexts, text)
			busyDone = append(busyDone, done)
		},
	}
	mux := http.NewServeMux()
	for _, r := range svc.Routes() {
		mux.HandleFunc(r.Pattern, r.Handler)
	}

	// Bad channel -> 400.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/usercal/response?ch=3", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ch=3 status %d, want 400", rec.Code)
	}

	// Good CH1 calibration -> 200.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/usercal/response?ch=1&comment=10x+ground+lead", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("response: %d %s", rec.Code, rec.Body)
	}
	if !sawActiveSetup {
		t.Error("scope was not configured to CH1 On, CH2 Off, Normal, Edge C1 Rise, Auto during capture")
	}
	// All settings restored.
	for id, want := range map[string]string{
		"ch1.on": "On", "ch2.on": "On", "ch1.probe": "10x", "time.tdiv": "500us",
		"trig.type": "Pulse", "trig.edge": "C2 Fall", "trig.mode": "Normal", "acq.mode": "Average",
	} {
		if s.rows[id] != want {
			t.Errorf("row %s = %q after restore, want %q", id, s.rows[id], want)
		}
	}
	var body struct {
		Response analog.ChannelResponse `json:"response"`
		Summary  string                 `json:"summary"`
		UserCal  *analog.UserCal        `json:"user_cal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Response.Ch != 1 || body.Response.Probe != 10 || body.Response.Comment != "10x ground lead" || len(body.Response.H) < 25 {
		t.Fatalf("unexpected response entry: %+v", body.Response)
	}
	if !strings.HasPrefix(body.Summary, "Response calibration done: CH1") {
		t.Errorf("summary = %q", body.Summary)
	}
	if len(busyDone) < 3 || busyDone[len(busyDone)-1] >= 0 || busyTexts[len(busyTexts)-1] != body.Summary {
		t.Errorf("busy screen at end: %q at %v", busyTexts, busyDone)
	}
	saved, err := analog.LoadUserCal(svc.Path)
	if err != nil || saved == nil {
		t.Fatalf("LoadUserCal: %v, %v", saved, err)
	}
	if saved.GainAt(0, 1) != 1.02 {
		t.Errorf("existing gain lost: %g", saved.GainAt(0, 1))
	}
	if gotR, ok := saved.ResponseFor(1); !ok || gotR.Probe != 10 || len(gotR.H) != len(body.Response.H) {
		t.Errorf("saved response mismatch: %+v, %v", gotR, ok)
	}

	// Refusal on CH2 (non-full-rate) -> 409, nothing changed, settings restored.
	s.rawFn = func(_ int, afterSeq uint64) (RawRecord, error) {
		return RawRecord{Seq: afterSeq + 1, Samples: make([]float64, 4096), SampleS: 1e-6, FullRate: false}, nil
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/usercal/response?ch=2", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("non-full-rate status %d, want 409 (%s)", rec.Code, rec.Body)
	}
	if _, ok := s.fe.UserCal().ResponseFor(2); ok {
		t.Error("refused CH2 response was stored")
	}
	if s.rows["ch1.on"] != "On" || s.rows["ch2.on"] != "On" || s.rows["time.tdiv"] != "500us" {
		t.Errorf("settings not restored after refusal: %v", s.rows)
	}

	// Scope error (e.g. a scope unable to supply full-rate raw records) -> 409,
	// nothing stored, settings restored.
	s.rawFn = func(int, uint64) (RawRecord, error) {
		return RawRecord{}, errors.New("full-rate raw records not supported")
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/usercal/response?ch=2", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not supported") {
		t.Fatalf("scope error status %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.fe.UserCal().ResponseFor(2); ok {
		t.Error("response stored after scope error")
	}
	if s.rows["ch1.on"] != "On" || s.rows["ch2.on"] != "On" || s.rows["time.tdiv"] != "500us" {
		t.Errorf("settings not restored after scope error: %v", s.rows)
	}
}

// buildDSF2 builds a wire-compatible DSF2 frame for HTTPScope.RawRecord tests.
func buildDSF2(hdr map[string]any, payload []byte) []byte {
	js, _ := json.Marshal(hdr)
	out := make([]byte, 0, 8+len(js)+8+len(payload))
	out = append(out, 'D', 'S', 'F', '2', 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(js)))
	out = append(out, js...)
	for len(out)&7 != 0 {
		out = append(out, 0)
	}
	return append(out, payload...)
}

// HTTPScope.RawRecord decodes both u8 and Q8.8 u16 DSF2 frames, retries
// unchanged replies, flags non-full-rate frames, and EndRawLease ends the lease.
// TRLC-LINKS: REQ-BRD-015
func TestHTTPScopeRawRecord(t *testing.T) {
	var calls atomic.Int32
	var ended atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/frame.bin", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("lease") == "raw" && q.Get("end") == "1" {
			ended.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if q.Get("raw") != "1" || q.Get("lease") != "raw" {
			http.Error(w, "missing raw/lease", http.StatusBadRequest)
			return
		}
		switch calls.Add(1) {
		case 1:
			// Unchanged reply -> client must retry.
			_, _ = w.Write(buildDSF2(map[string]any{"seq": 5, "unchanged": true}, nil))
		case 2:
			// Q8.8 u16 full-rate frame on CH1.
			words := []uint16{128 << 8, (150 << 8) + 128, (100 << 8) + 64}
			pl := make([]byte, 2*len(words))
			for i, v := range words {
				binary.LittleEndian.PutUint16(pl[2*i:], v)
			}
			_, _ = w.Write(buildDSF2(map[string]any{
				"seq": 6, "raw": true, "content": "raw-full-rate", "sample_s": 1e-9, "acq_decim": 1,
				"traces": []map[string]any{{"ch": 0, "fmt": map[string]any{"bits": 8, "storage": "u16", "frac": 8}}},
				"segs":   []map[string]any{{"ch": 0, "role": "raw", "storage": "u16", "n": len(words), "at": 0}},
			}, pl))
		case 3:
			// Decimated u8 frame on CH2 (FullRate must be false).
			pl := []byte{10, 20, 30, 40}
			_, _ = w.Write(buildDSF2(map[string]any{
				"seq": 7, "raw": true, "content": "raw-decimated", "sample_s": 1e-7, "acq_decim": 50,
				"traces": []map[string]any{{"ch": 1, "fmt": map[string]any{"bits": 8, "storage": "u8", "frac": 0}}},
				"segs":   []map[string]any{{"ch": 1, "role": "raw", "storage": "u8", "n": len(pl), "at": 0}},
			}, pl))
		default:
			// Envelope-flagged frame (FullRate must be false even if content says raw-full-rate).
			pl := []byte{100, 120}
			_, _ = w.Write(buildDSF2(map[string]any{
				"seq": 8, "raw": true, "content": "raw-full-rate", "flags": []string{"envelope"}, "sample_s": 1e-9, "acq_decim": 1,
				"traces": []map[string]any{{"ch": 0, "fmt": map[string]any{"bits": 8, "storage": "u8", "frac": 0}}},
				"segs":   []map[string]any{{"ch": 0, "role": "raw", "storage": "u8", "n": len(pl), "at": 0}},
			}, pl))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := HTTPScope{Base: srv.URL}

	rec, err := h.RawRecord(t.Context(), 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Seq != 6 || !rec.FullRate || rec.SampleS != 1e-9 || len(rec.Samples) != 3 ||
		rec.Samples[0] != 128 || rec.Samples[1] != 150.5 || rec.Samples[2] != 100.25 {
		t.Errorf("Q8.8 raw record = %+v", rec)
	}
	rec2, err := h.RawRecord(t.Context(), 1, 6)
	if err != nil {
		t.Fatal(err)
	}
	if rec2.Seq != 7 || rec2.FullRate || len(rec2.Samples) != 4 || rec2.Samples[3] != 40 {
		t.Errorf("u8 decimated record = %+v", rec2)
	}
	rec3, err := h.RawRecord(t.Context(), 0, 7)
	if err != nil {
		t.Fatal(err)
	}
	if rec3.Seq != 8 || rec3.FullRate {
		t.Errorf("envelope record marked full rate: %+v", rec3)
	}
	if err := h.EndRawLease(t.Context()); err != nil || !ended.Load() {
		t.Errorf("EndRawLease: err=%v, ended=%v", err, ended.Load())
	}
}

// A 5 MHz ideal square (odd harmonics 10 MHz apart on a 4 MHz grid) through a
// smooth 2-pole response recovers within 0.3 dB at every grid point without
// repeated neighbouring points, and still stops at the last grid point with
// kept harmonics on both sides.
// TRLC-LINKS: REQ-BRD-015
func TestFitResponseSparseHarmonics(t *testing.T) {
	const (
		sampleS  = 1e-9
		n        = 16384
		count    = 60
		f0       = 5.0e6
		fc       = 80e6
		vpp      = 150.0
		noiseStd = 0.5
	)
	resp := func(f float64) float64 {
		u := f / fc
		return 1.0 / (1.0 + u*u)
	}
	recs := synthSquareRecords(count, n, sampleS, f0, 0.5, vpp, 128, noiseStd, false, resp)
	got, err := FitResponse(recs, analog.ResponseDfHz)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.H) != 51 { // 0..200 MHz in 4 MHz steps
		t.Fatalf("got %d points, want 51 (0..200 MHz)", len(got.H))
	}
	for i, h := range got.H {
		f := float64(i) * got.DfHz
		want := resp(f) / resp(f0)
		if i == 0 {
			want = 1
		}
		if errDB := math.Abs(20 * math.Log10(h/want)); errDB > 0.3 {
			t.Errorf("at %.0f MHz: got %.4f, want %.4f (%.2f dB > 0.3 dB)", f/1e6, h, want, errDB)
		}
	}
	// Above the 5 MHz fundamental (index >= 2: 8..200 MHz; 0 and 4 MHz are
	// both anchored to 1.0 between DC and f0), no two neighbouring grid points
	// may repeat on a strictly rolling-off 2-pole response.
	for i := 2; i < len(got.H); i++ {
		if got.H[i] == got.H[i-1] {
			t.Errorf("repeated neighbour at %.0f MHz and %.0f MHz: %.6f",
				float64(i-1)*got.DfHz/1e6, float64(i)*got.DfHz/1e6, got.H[i])
		}
	}

	// Table must still stop at the last grid frequency with kept harmonics on
	// both sides: if harmonics vanish above 105 MHz, the table ends at 104 MHz
	// (27 points: 0..104 MHz), never extrapolating to 108 MHz.
	bandLimited := func(f float64) float64 {
		if f > 110e6 {
			return 0
		}
		return resp(f)
	}
	recsBL := synthSquareRecords(count, n, sampleS, f0, 0.5, vpp, 128, noiseStd, false, bandLimited)
	gotBL, err := FitResponse(recsBL, analog.ResponseDfHz)
	if err != nil {
		t.Fatal(err)
	}
	if topMHz := float64(len(gotBL.H)-1) * gotBL.DfHz / 1e6; topMHz != 104 {
		t.Errorf("band-limited top grid point = %.0f MHz (%d points), want 104 MHz (27 points)", topMHz, len(gotBL.H))
	}
}

// Stale non-full-rate or short leading records after the settings change are
// discarded until a full-rate record with enough samples arrives; during
// collection up to 10 bad records are discarded and more than 10 refuse.
// TRLC-LINKS: REQ-BRD-015
func TestMeasureResponseStaleAndMidRunDiscards(t *testing.T) {
	origRecs, origSettle, origWait := ResponseRecords, ResponseSettle, ResponseFullRateWait
	defer func() { ResponseRecords, ResponseSettle, ResponseFullRateWait = origRecs, origSettle, origWait }()
	ResponseRecords, ResponseSettle, ResponseFullRateWait = 16, 0, 40*time.Millisecond

	resp := func(f float64) float64 {
		u := f / 90e6
		return 1.0 / (1.0 + u*u)
	}
	synth := synthSquareRecords(ResponseRecords+4, 16384, 1e-9, 1e6, 0.5, 150, 128, 0.5, false, resp)

	t.Run("stale leading records discarded before counting", func(t *testing.T) {
		s := newFake()
		s.rows["ch1.on"], s.rows["ch2.on"] = "On", "On"
		s.rows["time.tdiv"] = "500us"
		s.rawStale = []RawRecord{
			{Samples: make([]float64, 4096), SampleS: 16e-9, FullRate: false},
			{Samples: make([]float64, 4096), SampleS: 16e-9, FullRate: false},
			{Samples: make([]float64, 512), SampleS: 1e-9, FullRate: true},
			{Samples: make([]float64, 4096), SampleS: 16e-9, FullRate: false},
		}
		var goodIdx int
		s.rawFn = func(_ int, afterSeq uint64) (RawRecord, error) {
			rec := synth[goodIdx%len(synth)]
			goodIdx++
			rec.Seq = afterSeq + 1
			return rec, nil
		}
		var sawCountWhileStale bool
		report := func(text string, _ float64) {
			if len(s.rawStale) > 0 && strings.Contains(text, "(1/") {
				sawCountWhileStale = true
			}
		}
		_, res, err := MeasureResponse(t.Context(), s, nil, 1, "", report)
		if err != nil {
			t.Fatalf("MeasureResponse failed after stale leading records: %v", err)
		}
		if sawCountWhileStale {
			t.Error("started counting records before stale leading records were drained")
		}
		if len(res.H) < 25 {
			t.Errorf("got %d response points, want >= 25", len(res.H))
		}
		if s.rows["ch2.on"] != "On" || s.rows["time.tdiv"] != "500us" {
			t.Errorf("settings not restored: %v", s.rows)
		}
	})

	t.Run("up to 10 mid-run discards succeed", func(t *testing.T) {
		s := newFake()
		s.rows["ch1.on"], s.rows["ch2.on"] = "On", "On"
		var call, goodIdx int
		s.rawFn = func(_ int, afterSeq uint64) (RawRecord, error) {
			call++
			// Call 1 is warm-up full-rate; call 2 is record 1 (16384 samples); then
			// inject 10 bad records interleaved during collection: 6 non-full-rate,
			// 2 under 1024 samples, and 2 far shorter than the 16384-sample records.
			if call >= 3 && call <= 21 && call%2 == 1 {
				switch {
				case call <= 13:
					return RawRecord{Seq: afterSeq + 1, Samples: make([]float64, 4096), SampleS: 16e-9, FullRate: false}, nil
				case call <= 17:
					return RawRecord{Seq: afterSeq + 1, Samples: make([]float64, 512), SampleS: 1e-9, FullRate: true}, nil
				default:
					return RawRecord{Seq: afterSeq + 1, Samples: make([]float64, 2048), SampleS: 1e-9, FullRate: true}, nil
				}
			}
			rec := synth[goodIdx%len(synth)]
			goodIdx++
			rec.Seq = afterSeq + 1
			return rec, nil
		}
		_, res, err := MeasureResponse(t.Context(), s, nil, 1, "", nil)
		if err != nil {
			t.Fatalf("MeasureResponse failed with 10 mid-run discards: %v", err)
		}
		if len(res.H) < 25 {
			t.Errorf("got %d response points, want >= 25", len(res.H))
		}
	})

	t.Run("more than 10 mid-run discards refuse", func(t *testing.T) {
		s := newFake()
		s.rows["ch1.on"], s.rows["ch2.on"] = "On", "On"
		s.rows["time.tdiv"] = "500us"
		var call, goodIdx int
		s.rawFn = func(_ int, afterSeq uint64) (RawRecord, error) {
			call++
			// Call 1 is warm-up full-rate; calls 2..12 are 11 non-full-rate records.
			if call >= 2 && call <= 12 {
				return RawRecord{Seq: afterSeq + 1, Samples: make([]float64, 4096), SampleS: 16e-9, FullRate: false}, nil
			}
			rec := synth[goodIdx%len(synth)]
			goodIdx++
			rec.Seq = afterSeq + 1
			return rec, nil
		}
		_, _, err := MeasureResponse(t.Context(), s, nil, 1, "", nil)
		if err == nil || !strings.Contains(err.Error(), "full sample rate") {
			t.Fatalf("11 discards: err = %v, want refusal mentioning full sample rate", err)
		}
		if call != 12 {
			t.Errorf("stopped on call %d, want 12 (1 warm + 11 discards)", call)
		}
		if s.rows["ch2.on"] != "On" || s.rows["time.tdiv"] != "500us" {
			t.Errorf("settings not restored after refusal: %v", s.rows)
		}
	})

	t.Run("no full-rate record within wait refuses with sample interval", func(t *testing.T) {
		s := newFake()
		s.rows["ch1.on"], s.rows["ch2.on"] = "On", "On"
		s.rows["time.tdiv"] = "500us"
		s.rawFn = func(_ int, afterSeq uint64) (RawRecord, error) {
			return RawRecord{Seq: afterSeq + 1, Samples: make([]float64, 4096), SampleS: 16e-9, FullRate: false}, nil
		}
		_, _, err := MeasureResponse(t.Context(), s, nil, 1, "", nil)
		if err == nil {
			t.Fatal("expected refusal when no full-rate record arrives")
		}
		for _, want := range []string{"16 ns", "one channel at the full rate"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not contain %q", err.Error(), want)
			}
		}
		if s.rows["ch2.on"] != "On" || s.rows["time.tdiv"] != "500us" {
			t.Errorf("settings not restored after timeout: %v", s.rows)
		}
	})
}

// When the client closes the POST /api/usercal/response request mid-run, the
// screen text says so in plain words (never an internal HTTP URL), the raw
// lease is ended, and the scope settings are restored.
// TRLC-LINKS: REQ-BRD-015
func TestResponseClosedRequest(t *testing.T) {
	origRecs, origSettle := ResponseRecords, ResponseSettle
	defer func() { ResponseRecords, ResponseSettle = origRecs, origSettle }()
	ResponseRecords, ResponseSettle = 16, 0

	var rowMu sync.Mutex
	rows := map[string]string{
		"ch1.on": "On", "ch2.on": "On",
		"ch1.probe": "10x", "ch2.probe": "1x",
		"ch1.vdiv": "1V", "ch2.vdiv": "500mV",
		"ch1.offset": "0V", "ch2.offset": "0V",
		"ch1.coupling": "DC", "ch2.coupling": "DC",
		"time.tdiv": "500us",
		"trig.type": "Pulse", "trig.edge": "C2 Fall", "trig.mode": "Normal",
		"acq.mode": "Average",
	}
	var frameCalls atomic.Int32
	var leaseEnded atomic.Bool
	inFlight := make(chan struct{})
	var closeInFlight sync.Once

	pl := make([]byte, 4096)
	for i := range pl {
		pl[i] = 128
	}

	scopeMux := http.NewServeMux()
	scopeMux.HandleFunc("GET /api/sheets", func(w http.ResponseWriter, _ *http.Request) {
		rowMu.Lock()
		var list []map[string]string
		for id, text := range rows {
			list = append(list, map[string]string{"ID": id, "Text": text})
		}
		rowMu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"Tabs": []any{map[string]any{"Rows": list}}})
	})
	scopeMux.HandleFunc("POST /api/sheets/set", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Row   string   `json:"row"`
			Text  string   `json:"text"`
			Value *float64 `json:"value"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rowMu.Lock()
		if body.Value != nil {
			rows[body.Row] = fmt.Sprintf("%g", *body.Value)
		} else {
			rows[body.Row] = body.Text
		}
		rowMu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	})
	scopeMux.HandleFunc("GET /api/frame.bin", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("lease") == "raw" && q.Get("end") == "1" {
			leaseEnded.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		n := frameCalls.Add(1)
		if n <= 2 {
			_, _ = w.Write(buildDSF2(map[string]any{
				"seq": n, "raw": true, "content": "raw-full-rate", "sample_s": 1e-9, "acq_decim": 1,
				"traces": []map[string]any{{"ch": 0, "fmt": map[string]any{"bits": 8, "storage": "u8", "frac": 0}}},
				"segs":   []map[string]any{{"ch": 0, "role": "raw", "storage": "u8", "n": len(pl), "at": 0}},
			}, pl))
			return
		}
		closeInFlight.Do(func() { close(inFlight) })
		<-r.Context().Done()
	})
	scopeSrv := httptest.NewServer(scopeMux)
	defer scopeSrv.Close()

	fe := &fakeFront{}
	var busyMu sync.Mutex
	var lastBusy string
	svc := &Service{
		Path:  filepath.Join(t.TempDir(), analog.UserCalFile("cml")),
		Front: fe,
		Scope: HTTPScope{Base: scopeSrv.URL},
		Apply: func(u *analog.UserCal) { fe.u = u },
		Busy: func(text string, _ float64) {
			busyMu.Lock()
			lastBusy = text
			busyMu.Unlock()
		},
	}
	mux := http.NewServeMux()
	for _, r := range svc.Routes() {
		mux.HandleFunc(r.Pattern, r.Handler)
	}

	reqCtx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(reqCtx, http.MethodPost, "/api/usercal/response?ch=1", nil))
	}()

	select {
	case <-inFlight:
		cancel()
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timed out waiting for in-flight raw record request")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not finish after request was cancelled")
	}

	busyMu.Lock()
	screen := lastBusy
	busyMu.Unlock()
	if !strings.HasPrefix(screen, "Response calibration stopped\n") {
		t.Errorf("screen text = %q, want Response calibration stopped header", screen)
	}
	for _, bad := range []string{"http://", "https://", "/api/", "frame.bin", "context canceled"} {
		if strings.Contains(screen, bad) {
			t.Errorf("screen text %q leaks %q", screen, bad)
		}
	}
	if !strings.Contains(strings.ToLower(screen), "closed") {
		t.Errorf("screen text %q does not say in plain words that the request was closed", screen)
	}

	// Progress route reports the same plain message.
	prec := httptest.NewRecorder()
	mux.ServeHTTP(prec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/usercal/progress", nil))
	var p Progress
	if err := json.Unmarshal(prec.Body.Bytes(), &p); err != nil || p.Running || p.Text != screen {
		t.Errorf("progress = %+v (err=%v), want not running with text %q", p, err, screen)
	}

	// Direct check that stopped() never leaks a URL even if given a *url.Error.
	uErr := &url.Error{
		Op:  "Get",
		URL: "http://127.0.0.1:8080/api/frame.bin?raw=1&lease=raw&since=1019&waitms=2000",
		Err: context.Canceled,
	}
	if got := stopped(uErr); strings.Contains(got, "http://") || strings.Contains(got, "/api/") || !strings.Contains(strings.ToLower(got), "closed") {
		t.Errorf("stopped(url.Error{Canceled}) = %q", got)
	}

	// Settings and raw lease were restored, and calibration was untouched.
	if !leaseEnded.Load() {
		t.Error("EndRawLease was not called after cancelled request")
	}
	rowMu.Lock()
	for id, want := range map[string]string{
		"ch1.on": "On", "ch2.on": "On", "time.tdiv": "500us",
		"trig.type": "Pulse", "trig.edge": "C2 Fall", "trig.mode": "Normal", "acq.mode": "Average",
	} {
		if rows[id] != want {
			t.Errorf("row %s = %q after restore, want %q", id, rows[id], want)
		}
	}
	rowMu.Unlock()
	if fe.UserCal() != nil {
		t.Errorf("calibration modified on cancelled run: %+v", fe.UserCal())
	}
}
