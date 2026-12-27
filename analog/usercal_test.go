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
		`not json`,
	} {
		if _, err := ParseUserCal([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
	good := `{"comment":"bench","zero":{"vdiv_v":[1],"c1_v":[0.02],"c2_v":[-0.01]},"gain":{"vdiv_v":[0.5],"c1":[1.01],"c2":[0.99]}}`
	if _, err := ParseUserCal([]byte(good)); err != nil {
		t.Errorf("a good file refused: %v", err)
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
