// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labeth/open-sds1000-board/cal"
)

// A user calibration's gain factors multiply the file's trims at the
// ranges they name (the zoomed steps with their 10 mV range) and leave the
// others; its zeros replace the built-in trim at the steps they name, both
// channels, and leave the others; none restores the factory's.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
func TestUserCalOverTheFactory(t *testing.T) {
	tab := cal.Defaults()
	for ch := range 2 {
		for vd := range tab.Trim[ch] {
			tab.Trim[ch][vd] = 1.02
		}
	}
	f := New(nil, nil, tab)
	base := &ZeroTrim{VdivV: []float64{.01, 1}, C1V: []float64{.004, .05}, C2V: []float64{-.003, .04}}
	u, err := (*UserCal)(nil).WithGain(1, .01, 1.01)
	if err != nil {
		t.Fatal(err)
	}
	if u, err = u.WithZeros(1, .07, -.02); err != nil {
		t.Fatal(err)
	}
	f.SetUserCal(u, base, "user-cal-x.json")
	for _, c := range []struct {
		ch         int
		vdiv, want float64
	}{
		{1, .01, 1.02 * 1.01}, {1, .005, 1.02 * 1.01}, {0, .01, 1.02}, {1, .1, 1.02},
	} {
		if got := f.GainTrim(c.ch, c.vdiv); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("C%d at %g V/div: trim %g, want %g", c.ch+1, c.vdiv, got, c.want)
		}
	}
	for _, c := range []struct {
		ch         int
		vdiv, want float64
	}{
		{0, 1, .07}, {1, 1, -.02}, {0, .01, .004}, {1, .01, -.003},
	} {
		if got := f.ZeroTrimAt(c.ch, c.vdiv); got != c.want {
			t.Errorf("C%d at %g V/div: zero %g, want %g", c.ch+1, c.vdiv, got, c.want)
		}
	}
	f.SetUserCal(nil, base, "")
	if got := f.GainTrim(1, .01); got != 1.02 {
		t.Errorf("without the user calibration: trim %g, want the file's 1.02", got)
	}
	if got := f.ZeroTrimAt(0, 1); got != .05 {
		t.Errorf("without the user calibration: zero %g, want the built-in .05", got)
	}
	if f.UserCal() != nil {
		t.Error("a user calibration reported after none was set")
	}
}

// A file with any fault is refused whole: a step off the ladder, a gain
// factor a wrong reference would give, a zero beyond the range's reach,
// mismatched lists.
// TRLC-LINKS: REQ-BRD-015
func TestUserCalRefusesFaults(t *testing.T) {
	for _, bad := range []string{
		`{"gain":{"vdiv_v":[0.3],"c1":[1],"c2":[1]}}`,
		`{"gain":{"vdiv_v":[1],"c1":[10],"c2":[1]}}`,
		`{"gain":{"vdiv_v":[1],"c1":[1]}}`,
		`{"zero":{"vdiv_v":[0.01],"c1_v":[5],"c2_v":[0]}}`,
		`{"zero":{"vdiv_v":[1,2],"c1_v":[0],"c2_v":[0]}}`,
		`{"response":[{"ch":0,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":3,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1]},{"ch":1,"probe":1,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,0.005,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,4.5,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":5e5,"h":[1,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":12e6,"h":[1,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":0.5,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1],"f3_hz":-1}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1],"source_hz":-1}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[0.01,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[0.2,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1.01,1,1,1,1,1,1,1]}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1],"f3_hz":1e300}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1],"f3_hz":30e6}]}`,
		`{"response":[{"ch":1,"probe":10,"df_hz":4e6,"h":[1,1,1,1,1,1,1,1],"source_hz":1.1e8}]}`,
		`not json`,
	} {
		if _, err := ParseUserCal([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
	good := `{"comment":"bench","zero":{"vdiv_v":[1],"c1_v":[0.02],"c2_v":[-0.01]},"gain":{"vdiv_v":[0.5],"c1":[1.01],"c2":[0.99]}}`
	u, err := ParseUserCal([]byte(good))
	if err != nil {
		t.Errorf("a good file refused: %v", err)
	}
	if u != nil && len(u.Response) != 0 {
		t.Errorf("older file without response got %+v", u.Response)
	}
	if raw, err := json.Marshal(u); err != nil || strings.Contains(string(raw), `"response"`) {
		t.Errorf("older file without response changed on marshal: %v %s", err, raw)
	}
}

// Saved and loaded, a user calibration is the same; no file is none, and
// saving none removes it.
// TRLC-LINKS: REQ-BRD-015
func TestUserCalSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), UserCalFile("x"))
	if u, err := LoadUserCal(path); u != nil || err != nil {
		t.Fatalf("no file: %v, %v", u, err)
	}
	u, _ := (*UserCal)(nil).WithZeros(.5, .01, .02)
	u, _ = u.WithGain(0, 2, 1.03)
	u.Comment = "measured 2026-12-21"
	if err := SaveUserCal(path, u); err != nil {
		t.Fatal(err)
	}
	got, err := LoadUserCal(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Comment != u.Comment || got.Zero.C2V[0] != .02 || got.Gain.C1[0] != 1.03 || got.Gain.C2[0] != 1 {
		t.Errorf("loaded %+v %+v %+v", got, got.Zero, got.Gain)
	}
	if err := SaveUserCal(path, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("saving none left the file")
	}
	if err := os.WriteFile(path, []byte(`{"gain":{"vdiv_v":[1],"c1":[3],"c2":[1]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadUserCal(path); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("a faulty file loaded: %v", err)
	}
}

// Points at a step fit its factor in least squares; a point on the other
// channel or another step leaves it; a point a wrong voltage would give
// is refused.
// TRLC-LINKS: REQ-BRD-015
func TestUserCalPoints(t *testing.T) {
	u, err := (*UserCal)(nil).WithPoint(GainPoint{Ch: 1, VdivV: .5, TrueV: 1.5, ReadV: 1.48})
	if err != nil {
		t.Fatal(err)
	}
	if u, err = u.WithPoint(GainPoint{Ch: 1, VdivV: .5, TrueV: 1.2, ReadV: 1.19, Comment: "second cell"}); err != nil {
		t.Fatal(err)
	}
	if u, err = u.WithPoint(GainPoint{Ch: 2, VdivV: .5, TrueV: 1.5, ReadV: 1.5}); err != nil {
		t.Fatal(err)
	}
	want := (1.5*1.48 + 1.2*1.19) / (1.48*1.48 + 1.19*1.19)
	if got := u.Gain.C1[0]; math.Abs(got-want) > 1e-12 || u.Gain.C2[0] != 1 {
		t.Errorf("factors C1 %g (want %g), C2 %g (want 1)", got, want, u.Gain.C2[0])
	}
	if n := len(u.PointsAt(1, .5)); n != 2 {
		t.Errorf("%d C1 points at 0.5 V/div", n)
	}
	if _, err := u.WithPoint(GainPoint{Ch: 1, VdivV: .5, TrueV: 15, ReadV: 1.5}); err == nil {
		t.Error("a point reading a tenth was taken")
	}
	raw, _ := json.Marshal(u)
	back, err := ParseUserCal(raw)
	if err != nil || len(back.Points) != 3 || back.Points[1].Comment != "second cell" {
		t.Errorf("the points do not survive the file: %v %+v", err, back)
	}
}

// A measured offset scale multiplies the offset slope at its step; it is
// kept at the factory gain, so a gain factor there divides it; the code
// and its readback stay each other's inverse; none restores the built-in
// slope.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
func TestUserOffsetScale(t *testing.T) {
	f := New(nil, nil, nil)
	vd := Vdiv(BootDetent)
	base := f.OffsetK(0)
	u, err := (*UserCal)(nil).WithOffsetScales(vd, .9, 1.1)
	if err != nil {
		t.Fatal(err)
	}
	f.SetUserCal(u, nil, "x")
	if got := f.OffsetK(0); math.Abs(got-.9*base) > 1e-9 {
		t.Errorf("C1 slope %g, want %g", got, .9*base)
	}
	if got := f.OffsetK(1); math.Abs(got-1.1*base) > 1e-9 {
		t.Errorf("C2 slope %g, want %g", got, 1.1*base)
	}
	if u, err = u.WithGain(0, vd, 1.02); err != nil {
		t.Fatal(err)
	}
	f.SetUserCal(u, nil, "x")
	if got := f.OffsetK(0); math.Abs(got-.9/1.02*base) > 1e-9 {
		t.Errorf("C1 slope with a gain factor %g, want %g", got, .9/1.02*base)
	}
	code := f.OffsetCode(0, .5)
	if v := f.OffsetVolts(0, code); math.Abs(v-.5) > 1/f.OffsetK(0) {
		t.Errorf("readback %g of 0.5 V", v)
	}
	if _, err := u.WithOffsetScales(vd, .5, 1); err == nil {
		t.Error("a scale of 0.5 was taken")
	}
	if w := u.WithoutZeros(); w.OffsetScale != nil || w.Gain == nil {
		t.Error("WithoutZeros keeps the scales or drops the gains")
	}
	f.SetUserCal(nil, nil, "")
	if got := f.OffsetK(0); got != base {
		t.Errorf("without the calibration: %g, want %g", got, base)
	}
}

// The 2, 5 and 10 mV/div steps are one range with one gain factor: a point
// measured at any of them counts for all three, fitted with the others', and a
// factor of the 10 mV/div step kept before does not hide it. (Each step had its
// own entry, and the 10 mV/div one was the one used.)
// TRLC-LINKS: REQ-BRD-015
func TestOneGainFactorARange(t *testing.T) {
	u, err := (*UserCal)(nil).WithGain(0, .01, 1.02)
	if err != nil {
		t.Fatal(err)
	}
	if u, err = u.WithPoint(GainPoint{Ch: 1, VdivV: .002, TrueV: .0101, ReadV: .01}); err != nil {
		t.Fatal(err)
	}
	f := New(&fakeTr{}, func(time.Duration) {}, nil)
	f.SetUserCal(u, nil, "cal")
	for _, v := range []float64{.002, .005, .01} {
		if got := f.UserGainAt(0, v); math.Abs(got-1.01) > 1e-9 || math.Abs(u.GainAt(0, v)-got) > 1e-9 {
			t.Errorf("%g V/div: factor %g in use, %g stated, want 1.01", v, got, u.GainAt(0, v))
		}
		if got := u.GainAt(1, v); got != 1 {
			t.Errorf("%g V/div: C2's factor %g", v, got)
		}
	}
	if u, err = u.WithPoint(GainPoint{Ch: 1, VdivV: .01, TrueV: .0103, ReadV: .01}); err != nil {
		t.Fatal(err)
	}
	if got := u.GainAt(0, .005); math.Abs(got-1.02) > 1e-9 || len(u.PointsAt(1, .005)) != 2 {
		t.Errorf("a point at 2 mV/div and one at 10: factor %g of %d points, want 1.02 of 2", got, len(u.PointsAt(1, .005)))
	}
	if got := u.GainAt(0, .02); got != 1 {
		t.Errorf("20 mV/div, a range of its own: %g", got)
	}
}

// A calibration removed is off the stick when the call returns.
// TRLC-LINKS: REQ-BRD-015
func TestARemovedCalibrationIsSynced(t *testing.T) {
	dir := t.TempDir()
	path, synced := filepath.Join(dir, "user-cal.json"), ""
	was := syncDir
	defer func() { syncDir = was }()
	syncDir = func(d string) error {
		if _, err := os.Stat(path); err == nil {
			t.Error("synced before the file was removed")
		}
		synced = d
		return nil
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveUserCal(path, nil); err != nil || synced != dir {
		t.Errorf("removed: %v, synced %q", err, synced)
	}
}

// A channel's magnitude response survives saving and loading, replaces an
// older entry for its own channel while keeping the other channel's, stays
// intact across WithoutZeros and cloning, and refuses faulty values including
// lengths beyond 8..64 and non-finite numbers.
// TRLC-LINKS: REQ-BRD-015
func TestUserCalResponse(t *testing.T) {
	path := filepath.Join(t.TempDir(), UserCalFile("cml"))
	r1 := ChannelResponse{
		Ch:       1,
		Probe:    10,
		DfHz:     ResponseDfHz,
		H:        []float64{1, 1.01, 1.05, 1.15, 1.3, 1.5, 1.1, 0.72, 0.5, 0.48},
		F3Hz:     28.6e6,
		SourceHz: 1e6,
		Comment:  "10x ground lead",
	}
	r2 := ChannelResponse{
		Ch:       2,
		Probe:    1,
		DfHz:     ResponseDfHz,
		H:        []float64{1, 0.99, 0.97, 0.94, 0.9, 0.85, 0.78, 0.7},
		F3Hz:     27.7e6,
		SourceHz: 2.5e6,
	}
	u, err := (*UserCal)(nil).WithResponse(r2)
	if err != nil {
		t.Fatal(err)
	}
	u, err = u.WithResponse(r1)
	if err != nil {
		t.Fatal(err)
	}
	// Mutating the caller's slice must not mutate u.
	r1.H[1] = 3.9
	if got, ok := u.ResponseFor(1); !ok || got.H[1] != 1.01 || got.Probe != 10 || got.Comment != "10x ground lead" {
		t.Fatalf("ResponseFor(1) = %+v, %v", got, ok)
	}
	if len(u.Response) != 2 || u.Response[0].Ch != 1 || u.Response[1].Ch != 2 {
		t.Fatalf("responses not sorted by channel: %+v", u.Response)
	}
	// Replacing CH1 keeps CH2.
	r1New := ChannelResponse{
		Ch: 1, Probe: 10, DfHz: ResponseDfHz,
		H: []float64{1, 1, 0.99, 0.95, 0.9, 0.82, 0.74, 0.65}, F3Hz: 25.5e6, SourceHz: 2e6,
	}
	u, err = u.WithResponse(r1New)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveUserCal(path, u); err != nil {
		t.Fatal(err)
	}
	got, err := LoadUserCal(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Response) != 2 {
		t.Fatalf("loaded %d responses, want 2", len(got.Response))
	}
	g1, ok1 := got.ResponseFor(1)
	g2, ok2 := got.ResponseFor(2)
	if !ok1 || !ok2 || g1.SourceHz != 2e6 || len(g1.H) != 8 || g2.Probe != 1 || g2.Comment != "" {
		t.Errorf("loaded responses: %+v, %+v", g1, g2)
	}
	if w := got.WithoutZeros(); len(w.Response) != 2 {
		t.Errorf("WithoutZeros dropped responses: %+v", w.Response)
	}

	// Verify exact JSON field names and omitempty on comment.
	raw, err := json.Marshal(g2)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"ch", "probe", "df_hz", "h", "f3_hz", "source_hz"} {
		if _, ok := m[k]; !ok {
			t.Errorf("JSON missing key %q: %s", k, raw)
		}
	}
	if _, ok := m["comment"]; ok {
		t.Errorf("empty comment not omitted: %s", raw)
	}

	// Boundary lengths: 64 accepted, 65 refused; non-finite values refused.
	h64 := make([]float64, ResponseMaxPoints)
	for i := range h64 {
		h64[i] = 1
	}
	if _, err := (*UserCal)(nil).WithResponse(ChannelResponse{Ch: 1, Probe: 1, DfHz: ResponseMinDfHz, H: h64}); err != nil {
		t.Errorf("64 points at 1 MHz step refused: %v", err)
	}
	if _, err := (*UserCal)(nil).WithResponse(ChannelResponse{Ch: 1, Probe: 1, DfHz: ResponseMaxDfHz, H: h64[:ResponseMinPoints]}); err != nil {
		t.Errorf("8 points at 10 MHz step refused: %v", err)
	}
	hTol := append([]float64(nil), h64[:ResponseMinPoints]...)
	hTol[0] = 1.0005
	if _, err := (*UserCal)(nil).WithResponse(ChannelResponse{Ch: 1, Probe: 10, DfHz: ResponseDfHz, H: hTol, F3Hz: 28e6, SourceHz: 1e8}); err != nil {
		t.Errorf("valid boundary h[0]/f3_hz/source_hz refused: %v", err)
	}
	h65 := append(append([]float64(nil), h64...), 1)
	for _, bad := range []ChannelResponse{
		{Ch: 1, Probe: 1, DfHz: ResponseDfHz, H: h65},
		{Ch: 1, Probe: 1, DfHz: ResponseDfHz, H: []float64{1, math.NaN(), 1, 1, 1, 1, 1, 1}},
		{Ch: 1, Probe: 1, DfHz: ResponseDfHz, H: []float64{1, math.Inf(1), 1, 1, 1, 1, 1, 1}},
		{Ch: 1, Probe: 1, DfHz: math.NaN(), H: h64[:8]},
		{Ch: 1, Probe: 1, DfHz: ResponseDfHz, H: h64[:8], F3Hz: math.Inf(1)},
		{Ch: 1, Probe: 1, DfHz: ResponseDfHz, H: h64[:8], SourceHz: math.NaN()},
		{Ch: 1, Probe: math.Inf(1), DfHz: ResponseDfHz, H: h64[:8]},
	} {
		if _, err := (*UserCal)(nil).WithResponse(bad); err == nil {
			t.Errorf("faulty response accepted: %+v", bad)
		}
	}
}
