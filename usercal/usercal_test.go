// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package usercal

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labeth/open-sds1000-board/analog"
)

// fakeScope is a unit whose open inputs sit at zero(ch, vdiv) volts without
// a trim, whose channel 1 reads (1+gainErr) high, and whose input carries
// in volts (NaN: open).
type fakeScope struct {
	rows     map[string]string
	fe       *fakeFront
	in       [2]float64
	gainErr  [2]float64
	quiet    bool                               // no noise: an open input sits on one code
	slope    [2]float64                         // the true offset slope over the built-in (0: 1)
	zeroAt   func(ch int, vdiv float64) float64 // nil: zero
	rawStale []RawRecord                        // leading stale/short raw records returned before rawFn
	rawFn    func(ch int, afterSeq uint64) (RawRecord, error)
	sets     int
	dac      bool // the offset DAC's steps
}

func zero(ch int, vdiv float64) float64 { return float64(ch+1) * .1 * vdiv * (1 - 2*float64(ch)) }

func (s *fakeScope) Row(_ context.Context, id string) (string, error) {
	t, ok := s.rows[id]
	if !ok {
		return "", fmt.Errorf("no row %s", id)
	}
	return t, nil
}

func (s *fakeScope) SetRow(_ context.Context, id, t string) error {
	s.rows[id] = t
	s.sets++
	return nil
}

func (s *fakeScope) SetValue(_ context.Context, id string, v float64) error {
	s.rows[id] = fmt.Sprintf("%gV", v)
	s.sets++
	return nil
}

func (s *fakeScope) Record(context.Context) (codes [2][]uint8, vpc, off [2]float64, err error) {
	for ch := range 2 {
		vdiv, _ := parseVolts(s.rows[fmt.Sprintf("ch%d.vdiv", ch+1)])
		vpc[ch] = analog.RangeVdiv(vdiv) / 25
		off[ch], _ = parseVolts(s.rows[fmt.Sprintf("ch%d.offset", ch+1)])
		if s.dac { // the offset is a whole number of the DAC's steps
			step := 1 / 100.
			if vdiv <= .2 {
				step = 1 / 4800.
			}
			off[ch] = math.Round(off[ch]/step) * step
		}
		// the DAC moves by the slope in force; the input sees it through the
		// true slope
		through := s.fe.offsetScaleAt(ch, vdiv)
		if s.slope[ch] != 0 {
			through /= s.slope[ch]
		}
		z := zero
		if s.zeroAt != nil {
			z = s.zeroAt
		}
		v := s.in[ch]
		if math.IsNaN(v) {
			v = z(ch, vdiv) - s.fe.ZeroTrimAt(ch, vdiv)*through
		} else {
			v *= (1 + s.gainErr[ch]) * s.fe.UserGainAt(ch, vdiv)
		}
		x := make([]uint8, 4000)
		for i := range x {
			d := float64(i%20)/20 - .475 // an even dither: the mean survives the rounding
			if s.quiet {
				d = 0
			}
			x[i] = uint8(math.Round(128 + (v+off[ch]*through)/vpc[ch] + d))
		}
		codes[ch] = x
	}
	return codes, vpc, off, nil
}

func (s *fakeScope) RawRecord(ctx context.Context, ch int, afterSeq uint64) (RawRecord, error) {
	if err := ctx.Err(); err != nil {
		return RawRecord{}, err
	}
	if len(s.rawStale) > 0 {
		rec := s.rawStale[0]
		s.rawStale = s.rawStale[1:]
		if rec.Seq == 0 {
			rec.Seq = afterSeq + 1
		}
		return rec, nil
	}
	if s.rawFn != nil {
		return s.rawFn(ch, afterSeq)
	}
	return RawRecord{}, fmt.Errorf("no raw record configured for CH%d", ch+1)
}

// fakeFront is the user calibration over the built-in trim base.
type fakeFront struct {
	base map[float64][2]float64
	u    *analog.UserCal
}

func (f *fakeFront) ZeroTrimAt(ch int, vdiv float64) float64 {
	if f.u != nil && f.u.Zero != nil {
		for i, v := range f.u.Zero.VdivV {
			if v == vdiv {
				return [2]float64{f.u.Zero.C1V[i], f.u.Zero.C2V[i]}[ch]
			}
		}
	}
	return f.base[vdiv][ch]
}

func (f *fakeFront) UserGainAt(ch int, vdiv float64) float64 {
	if f.u != nil && f.u.Gain != nil {
		for i, v := range f.u.Gain.VdivV {
			if v == vdiv {
				return [2]float64{f.u.Gain.C1[i], f.u.Gain.C2[i]}[ch]
			}
		}
	}
	return 1
}
func (f *fakeFront) UserCal() *analog.UserCal { return f.u }

// offsetScaleAt is the offset scale in force: the file's (at the factory
// gain) over the gain factor, 1 without one.
func (f *fakeFront) offsetScaleAt(ch int, vdiv float64) float64 {
	if f.u != nil && f.u.OffsetScale != nil {
		for i, v := range f.u.OffsetScale.VdivV {
			if v == vdiv {
				return [2]float64{f.u.OffsetScale.C1[i], f.u.OffsetScale.C2[i]}[ch] / f.UserGainAt(ch, vdiv)
			}
		}
	}
	return 1
}

func newFake() *fakeScope {
	rows := map[string]string{}
	for _, id := range touched {
		rows[id] = "x"
	}
	rows["ch1.vdiv"], rows["ch2.vdiv"], rows["ch1.probe"], rows["ch2.probe"] = "1V", "500mV", "1x", "1x"
	return &fakeScope{rows: rows, fe: &fakeFront{base: map[float64][2]float64{1: {.03, -.02}}}, in: [2]float64{math.NaN(), math.NaN()}}
}

// The zeros measured with the inputs shorted are where they sit without a
// trim, whatever trim was in force; the settings come back.
// TRLC-LINKS: REQ-BRD-015
func TestMeasureZero(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	u, steps, err := MeasureZero(t.Context(), s, s.fe, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != len(Steps) {
		t.Fatalf("%d steps", len(steps))
	}
	for i, v := range u.Zero.VdivV {
		for ch, got := range [2]float64{u.Zero.C1V[i], u.Zero.C2V[i]} {
			// within half a code of the step
			if want := zero(ch, v); math.Abs(got-want) > v/50 {
				t.Errorf("C%d at %g V/div: zero %g, want %g", ch+1, v, got, want)
			}
		}
	}
	if s.rows["ch1.vdiv"] != "1V" || s.rows["ch2.vdiv"] != "500mV" || s.rows["trig.mode"] != "x" {
		t.Errorf("settings not restored: %v", s.rows)
	}
}

// An open input with no noise sits on one code, which no number of
// records averages below; the offset dither resolves it to a fraction of a
// code. A zero within the measurement's error keeps the trim in use.
// TRLC-LINKS: REQ-BRD-015
func TestMeasureZeroBelowACode(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	s.quiet = true
	s.fe.base = nil
	s.zeroAt = func(ch int, vdiv float64) float64 { return analog.RangeVdiv(vdiv) / 25 * [2]float64{.37, .02}[ch] }
	u, steps, err := MeasureZero(t.Context(), s, s.fe, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range steps {
		code := analog.RangeVdiv(r.VdivV) / 25
		if got, want := u.Zero.C1V[i], .37*code; math.Abs(got-want) > code/12 || r.Kept[0] {
			t.Errorf("C1 at %g V/div: zero %.3f codes (kept %v), want .37", r.VdivV, got/code, r.Kept[0])
		}
		if !r.Kept[1] || u.Zero.C2V[i] != 0 {
			t.Errorf("C2 at %g V/div: %.3f codes within the error %.3f, the trim not kept", r.VdivV, r.Read[1]/code, r.Error[1]/code)
		}
	}
}

// An input that is not open (a signal on it) stops the measurement with
// nothing changed.
// TRLC-LINKS: REQ-BRD-015
func TestMeasureZeroNeedsOpenInputs(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	s.in[1] = 3.3
	if u, _, err := MeasureZero(t.Context(), s, s.fe, nil, nil); err == nil || u != nil || !strings.Contains(err.Error(), "CH2") {
		t.Fatalf("a signal on C2 measured: %v, %v", u, err)
	}
	if s.rows["ch1.vdiv"] != "1V" {
		t.Error("settings not restored after the refusal")
	}
}

// A known voltage is measured at every step it fits; each step's factor
// makes the factory reading the voltage, a second voltage adds to the fit,
// a user factor in force does not enter the point, and a wrong voltage
// stops it with nothing changed.
// TRLC-LINKS: REQ-BRD-015
func TestMeasurePoint(t *testing.T) {
	Settle, DitherSettle = 0, 0
	if got := PointSteps(1.5); len(got) != 2 || got[0] != .5 || got[1] != 1 {
		t.Fatalf("steps for 1.5 V: %v", got)
	}
	s := newFake()
	s.in = [2]float64{1.5, math.NaN()}
	s.gainErr[0] = .03
	u, res, err := MeasurePoint(t.Context(), s, s.fe, nil, []int{0}, 1.5, "AA cell", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("%d results", len(res))
	}
	for _, r := range res {
		if math.Abs(r.Factor-1/1.03) > .002 || math.Abs(r.ErrorPct-3) > .2 || r.Points != 1 || r.Comment != "AA cell" {
			t.Errorf("at %g V/div: %+v", r.VdivV, r)
		}
	}
	s.fe.u = u // the factor in force: the next point is still the factory's reading
	s.in[0] = 1.2
	u2, res2, err := MeasurePoint(t.Context(), s, s.fe, u, []int{0}, 1.2, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res2 {
		if r.VdivV == .5 && (r.Points != 2 || math.Abs(r.ReadV/r.TrueV-1.03) > .002) {
			t.Errorf("second point at 0.5 V/div: %+v", r)
		}
	}
	if len(u2.Points) != 3 { // 1.2 V fits 0.5 V/div only
		t.Errorf("%d points, want 3", len(u2.Points))
	}
	if _, _, err := MeasurePoint(t.Context(), s, s.fe, u, []int{0}, 12, "", nil); err == nil {
		t.Error("12 V against 1.2 V at the input was measured")
	}
	if _, _, err := MeasurePoint(t.Context(), s, s.fe, u, []int{0}, .0001, "", nil); err == nil {
		t.Error("a voltage fitting no step was measured")
	}
}

// HTTPScope reads the record layout the web server writes and the rows.
// TRLC-LINKS: REQ-BRD-015
func TestHTTPScope(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/record.bin", func(w http.ResponseWriter, _ *http.Request) {
		js, _ := json.Marshal(map[string]any{"n": 3, "vpc1": .04, "vpc2": .02, "off1_v": .5, "off2_v": -.1})
		out := binary.LittleEndian.AppendUint32(nil, uint32(len(js)))
		out = append(append(out, js...), 1, 2, 3, 4, 5, 6)
		_, _ = w.Write(out)
	})
	mux.HandleFunc("GET /api/sheets", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Tabs":[{"Rows":[{"ID":"ch1.vdiv","Text":"1V"}]}]}`))
	})
	mux.HandleFunc("POST /api/sheets/set", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["row"] == "bad" {
			_, _ = w.Write([]byte(`{"Error":"no such row"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := HTTPScope{Base: srv.URL}
	codes, vpc, off, err := h.Record(t.Context())
	if err != nil || string(codes[0]) != "\x01\x02\x03" || string(codes[1]) != "\x04\x05\x06" || vpc != [2]float64{.04, .02} || off != [2]float64{.5, -.1} {
		t.Errorf("record: %v %v %v %v", codes, vpc, off, err)
	}
	if v, err := h.Row(t.Context(), "ch1.vdiv"); v != "1V" || err != nil {
		t.Errorf("row: %q %v", v, err)
	}
	if err := h.SetRow(t.Context(), "bad", "x"); err == nil {
		t.Error("a refused row change was not an error")
	}
}

// The zero measurement tells its progress by event: each dither point of
// each step one, the share done rising from 0 to 1 in equal parts.
// TRLC-LINKS: REQ-BRD-015
func TestMeasureZeroProgress(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	var done []float64
	var texts []string
	report := func(text string, d float64) { done, texts = append(done, d), append(texts, text) }
	if _, _, err := MeasureZero(t.Context(), s, s.fe, nil, report); err != nil {
		t.Fatal(err)
	}
	events := len(Steps) * (2*OffsetPoints + DitherPoints)
	var points []float64
	for i, d := range done {
		if strings.Contains(texts[i], "(") {
			points = append(points, d)
		}
	}
	if len(points) != events {
		t.Fatalf("%d point events, want %d", len(points), events)
	}
	for k, d := range points {
		if want := float64(k) / float64(events); math.Abs(d-want) > 1e-12 {
			t.Fatalf("event %d: done %g, want %g", k, d, want)
		}
	}
	if done[len(done)-1] != 1 || !strings.HasSuffix(texts[len(texts)-1], "done") {
		t.Errorf("last event %q at %g", texts[len(texts)-1], done[len(done)-1])
	}
	if texts[0] != "Zero calibration: 2 mV/div, inputs shorted to ground" {
		t.Errorf("first event %q", texts[0])
	}
}

// The zero route measures against the factory zeros (a user zero in force
// is taken out first, its gain factors stay), saves and applies the
// result, and leaves its table on the screen without a bar; the progress
// route reports the table.
// TRLC-LINKS: REQ-BRD-015
func TestZeroRoute(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	s.fe.u, _ = (*analog.UserCal)(nil).WithZeros(1, .5, .5)
	s.fe.u, _ = s.fe.u.WithGain(0, 1, 1.02)
	var shown []float64
	var last string
	svc := &Service{
		Path:  filepath.Join(t.TempDir(), analog.UserCalFile("x")),
		Front: s.fe,
		Scope: s,
		Apply: func(u *analog.UserCal) { s.fe.u = u },
		Busy:  func(text string, done float64) { shown, last = append(shown, done), text },
	}
	mux := http.NewServeMux()
	for _, r := range svc.Routes() {
		mux.HandleFunc(r.Pattern, r.Handler)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/usercal/zero", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("zero: %d %s", rec.Code, rec.Body)
	}
	var res struct {
		Steps []ZeroResult
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Steps {
		if r.VdivV == 1 && r.Was != [2]float64{.03, -.02} {
			t.Errorf("at 1 V/div measured from %v, want the factory's [.03 -.02]", r.Was)
		}
	}
	if k := s.fe.UserGainAt(0, 1); k != 1.02 {
		t.Errorf("the gain factor %g, want it kept", k)
	}
	if got, _ := analog.LoadUserCal(svc.Path); got == nil || got.Zero == nil {
		t.Error("the zeros were not saved")
	}
	if shown[len(shown)-1] >= 0 || !strings.HasPrefix(last, "Zero calibration done") || !strings.Contains(last, "500 mV/div") {
		t.Errorf("the screen at the end: %q at %g", last, shown[len(shown)-1])
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/usercal/progress", nil))
	var p Progress
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Running || p.Text != last {
		t.Errorf("progress %+v %v", p, err)
	}
}

// An offset slope off by 9 % (C1) and -5 % (C2), with a gain factor in
// force on C1, is measured into an offset scale: afterwards an offset of
// 3 divisions and offset 0 both read 0 V on the shorted inputs.
// TRLC-LINKS: REQ-BRD-015
func TestMeasureZeroOffsetScale(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	s.slope = [2]float64{1.09, .95}
	s.fe.base[1] = [2]float64{.3, -.2} // a factory trim the new slope must not rescale
	s.fe.u, _ = (*analog.UserCal)(nil).WithGain(0, 1, 1.02)
	u, steps, err := MeasureZero(t.Context(), s, s.fe, s.fe.u, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range steps {
		if r.VdivV == 1 && (math.Abs(r.OffsetError[0]-(1/1.09-1)*75) > .3 || r.OffsetKept[0] || r.OffsetKept[1]) {
			t.Errorf("at 1 V/div: offset error %+.2f codes (want %+.2f), kept %v", r.OffsetError[0], (1/1.09-1)*75, r.OffsetKept)
		}
	}
	s.fe.u = u
	s.rows["ch1.vdiv"], s.rows["ch2.vdiv"] = "1V", "1V"
	for _, at := range []float64{3, 0, -3} {
		m, _, _, err := ditherReading(t.Context(), s, 1, at, 16, func(int) {})
		if err != nil {
			t.Fatal(err)
		}
		for ch := range 2 {
			if math.Abs(m[ch]) > .02 { // half a code at 1 V/div
				t.Errorf("C%d at offset %+g div reads %+.4f V after the calibration", ch+1, at, m[ch])
			}
		}
	}
}

// A rare record with a large spread is read again; a spread that stays is
// the input's and stops the measurement.
// TRLC-LINKS: REQ-BRD-015
func TestRetakeSpreadRecord(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := &flakyScope{fakeScope: newFake(), every: 50}
	if _, _, err := MeasureZero(t.Context(), s, s.fe, nil, nil); err != nil {
		t.Fatalf("a record in 50 apart stopped it: %v", err)
	}
	s = &flakyScope{fakeScope: newFake(), every: 1}
	if _, _, err := MeasureZero(t.Context(), s, s.fe, nil, nil); err == nil {
		t.Error("every record apart was measured")
	}
}

// flakyScope's every-th record has its five cores 11 codes apart.
type flakyScope struct {
	*fakeScope
	every, n int
}

func (s *flakyScope) Record(ctx context.Context) (codes [2][]uint8, vpc, off [2]float64, err error) {
	codes, vpc, off, err = s.fakeScope.Record(ctx)
	s.n++
	if s.n%s.every == 0 {
		for ch := range 2 {
			x := append([]uint8(nil), codes[ch]...)
			for i := range x {
				x[i] = uint8(int(x[i]) + []int{-6, -4, 0, 4, 6}[i%5])
			}
			codes[ch] = x
		}
	}
	return codes, vpc, off, err
}

// A job's address opened with a GET says how to start it, beside a server
// whose root answers anything else with a 404.
// TRLC-LINKS: REQ-BRD-015
func TestJobsAnswerAGet(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", http.NotFound)
	for _, r := range (&Service{}).Routes() {
		mux.HandleFunc(r.Pattern, r.Handler)
	}
	for _, path := range []string{"/api/usercal/zero", "/api/usercal/point", "/api/usercal/response"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost || !strings.Contains(rec.Body.String(), "POST") {
			t.Errorf("GET %s: %d %q", path, rec.Code, rec.Body)
		}
	}
}

// probeScope is a scope whose V/div and offset rows are at the probe's tip: another probe
// factor scales them.
type probeScope struct{ *fakeScope }

func (s probeScope) SetRow(ctx context.Context, id, t string) error {
	if ch, ok := strings.CutSuffix(id, ".probe"); ok {
		var was, now float64
		if _, err := fmt.Sscanf(s.rows[id]+" "+t, "%gx %gx", &was, &now); err != nil {
			return err
		}
		for _, row := range []string{ch + ".vdiv", ch + ".offset"} {
			v, err := parseVolts(s.rows[row])
			if err != nil {
				return err
			}
			s.rows[row] = fmt.Sprintf("%gV", v*now/was)
		}
	}
	return s.fakeScope.SetRow(ctx, id, t)
}

// After a calibration with a 10x probe the V/div and the offset are those before it.
// TRLC-LINKS: REQ-BRD-015
func TestAProbeIsRestoredBeforeWhatItScales(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	s.rows["ch1.probe"], s.rows["ch1.vdiv"], s.rows["ch1.offset"] = "10x", "10V", "5V"
	s.rows["ch2.offset"] = "0V"
	if _, _, err := MeasureZero(t.Context(), probeScope{s}, s.fe, nil, nil); err != nil {
		t.Fatal(err)
	}
	if s.rows["ch1.probe"] != "10x" || s.rows["ch1.vdiv"] != "10V" || s.rows["ch1.offset"] != "5V" {
		t.Errorf("C1 is at %s, %s/div, %s", s.rows["ch1.probe"], s.rows["ch1.vdiv"], s.rows["ch1.offset"])
	}
}

// A calibration sent or deleted while one is measured is refused at once: it waited for the
// run's end and then replaced its result.
// TRLC-LINKS: REQ-BRD-015
func TestAChangeDuringARunIsRefused(t *testing.T) {
	s := &Service{Path: filepath.Join(t.TempDir(), "u.json"), Front: &fakeFront{}, Apply: func(*analog.UserCal) { t.Error("applied") }}
	mux := http.NewServeMux()
	for _, r := range s.Routes() {
		mux.HandleFunc(r.Pattern, r.Handler)
	}
	s.mu.Lock() // a run
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		done := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, "/api/usercal", strings.NewReader("{}")))
			done <- w.Code
		}()
		select {
		case code := <-done:
			if code != http.StatusConflict {
				t.Errorf("%s: status %d", method, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s waits for the run", method)
		}
	}
}

// At 2 and 5 mV/div, which are the 10 mV/div range drawn larger, the dither spans that
// range's codes and steps of the DAC: a quiet input's zero is found far below a code (0.4 mV).
// TRLC-LINKS: REQ-BRD-015
func TestTheZeroOfTheZoomedSteps(t *testing.T) {
	Settle, DitherSettle = 0, 0
	for _, z := range []float64{.00005, .00013, .00021, .00034} {
		s := newFake()
		s.quiet, s.dac, s.fe.base = true, true, nil
		s.zeroAt = func(int, float64) float64 { return z }
		u, steps, err := MeasureZero(t.Context(), s, s.fe, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range steps[:2] {
			if got := r.Read[0]; math.Abs(got-z) > .00006 { // an eighth of a code, the DAC's grid
				t.Errorf("%g V/div: a zero of %.3f mV reads %.3f mV (kept %v, zero %v)", r.VdivV, z*1e3, got*1e3, r.Kept[0], u.Zero.C1V[i])
			}
		}
	}
}

// faultyRecords fail in the program.
type faultyRecords struct{ *fakeScope }

func (faultyRecords) Record(context.Context) ([2][]uint8, [2]float64, [2]float64, error) {
	panic("a fault in the record")
}

// A fault in a calibration ends it: the calibration in use is as before, and the
// screen does not show it as running.
// TRLC-LINKS: REQ-BRD-015
func TestAFaultEndsTheCalibration(t *testing.T) {
	Settle, DitherSettle = 0, 0
	s := newFake()
	s.fe.u, _ = (*analog.UserCal)(nil).WithZeros(1, .5, .5)
	was := s.fe.u
	svc := &Service{Front: s.fe, Scope: faultyRecords{s}, Apply: func(u *analog.UserCal) { s.fe.u = u }}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no fault: it proves nothing")
			}
		}()
		svc.zero(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/usercal/zero", nil))
	}()
	if s.fe.u != was {
		t.Error("the calibration is not the one before")
	}
	if p := svc.progress; p.Running || !strings.Contains(p.Text, "a fault") {
		t.Errorf("progress %+v", p)
	}
}
