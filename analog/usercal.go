// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package analog

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/labeth/open-dso-core/fsguard"
	"github.com/labeth/open-dso-core/settings"
)

// UserCalFile is a scope's user calibration file name, beside the
// settings file in the stick's ota/ directory: each scope its own
// (user-cal-cml.json, user-cal-dl.json), so two scopes' firmware run on one
// unit, with their own converter clocks, never read each other's.
// TRLC-LINKS: REQ-BRD-015
func UserCalFile(scope string) string { return "user-cal-" + scope + ".json" }

// UserCal is a unit's own calibration on top of the factory file's
// (calibration.dat, which the firmware reads and never writes): the
// zero (inputs shorted to ground) at the V/div steps it names, replacing the built-in zero
// trim there, and a gain factor at the ranges it names, multiplying the
// file's digital gain trim. Steps and ranges it does not name keep the
// factory's (and the built-in trim's). Its own records' cores are
// measured live and need no entry.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
type UserCal struct {
	Comment string `json:"comment,omitempty"`
	// Zero is the zero: the input-referred volts an input shorted to ground
	// reads at offset 0 V without a trim (ZeroTrim's meaning).
	Zero *ZeroTrim `json:"zero,omitempty"`
	// Gain is each channel's gain factor at a V/div step, applied to the
	// step's analog range (the 2 and 5 mV/div zooms take the 10 mV range's).
	Gain *GainFactors `json:"gain,omitempty"`
	// OffsetScale is each channel's offset-DAC slope at a V/div step as
	// measured with the inputs shorted (the zero measurement), relative to
	// the built-in slope and at the factory gain: an offset of V volts moves
	// the trace by V there. Steps it does not name keep the built-in slope.
	OffsetScale *GainFactors `json:"offset_scale,omitempty"`
	// Points are known voltages measured (WithPoint): a step's factor in
	// Gain is the fit through its points.
	Points []GainPoint `json:"points,omitempty"`
	// Response is each channel's measured magnitude response (WithResponse),
	// at most one entry per channel (1 or 2), used to compensate analog
	// roll-off on the super-resolution stack.
	Response []ChannelResponse `json:"response,omitempty"`
}

// ChannelResponse is a channel's measured magnitude response (front end and
// probe together) on a uniform frequency grid from 0 Hz in DfHz steps: H[0]
// is 1 (the level at the fundamental) and H[k] is |H(k·DfHz)| relative to the
// fundamental.
// TRLC-LINKS: REQ-BRD-015
type ChannelResponse struct {
	Ch       int       `json:"ch"` // 1 or 2
	Probe    float64   `json:"probe"`
	DfHz     float64   `json:"df_hz"`
	H        []float64 `json:"h"`
	F3Hz     float64   `json:"f3_hz"`
	SourceHz float64   `json:"source_hz"`
	Comment  string    `json:"comment,omitempty"`
}

// Bounds on a channel's measured magnitude response (ChannelResponse).
const (
	ResponseDfHz      = 4e6  // default frequency step, Hz
	ResponseMinPoints = 8    // fewest grid points in H
	ResponseMaxPoints = 64   // most grid points in H
	ResponseMinH      = 0.01 // lowest linear magnitude believed (-40 dB)
	ResponseMaxH      = 4.0  // highest linear magnitude believed (+12 dB)
	ResponseMinDfHz   = 1e6  // narrowest grid step, Hz
	ResponseMaxDfHz   = 10e6 // widest grid step, Hz

	responseH0Tol       = 1e-3 // allowed distance of H[0] from 1
	responseMaxSourceHz = 1e8  // highest believed calibration square fundamental, Hz
)

// GainPoint is a known voltage measured on a channel at a V/div step: the
// volts at the input and what the factory calibration read for them.
type GainPoint struct {
	Ch      int     `json:"ch"` // 1 or 2
	VdivV   float64 `json:"vdiv_v"`
	TrueV   float64 `json:"true_v"`
	ReadV   float64 `json:"read_v"`
	Comment string  `json:"comment,omitempty"`
}

// GainFactors are gain factors at V/div steps: a reading's volts are
// multiplied by them, after the factory gain trim.
type GainFactors struct {
	VdivV []float64 `json:"vdiv_v"`
	C1    []float64 `json:"c1"`
	C2    []float64 `json:"c2"`
}

// The largest gain correction believed: a factor further from 1 is a
// mistaken reference (a 10x probe set at 1x is 10, a wrong range 2 or 2.5).
const (
	userGainMin = .8
	userGainMax = 1.25
)

// GainFactorOK reports whether k is a gain factor believed (0.8 to 1.25).
// TRLC-LINKS: REQ-BRD-015
func GainFactorOK(k float64) bool { return !math.IsNaN(k) && k >= userGainMin && k <= userGainMax }

// ParseUserCal reads and checks a user calibration: every step a detent,
// every zero within its range's offset reach, every gain factor within
// 0.8 to 1.25. A file with any fault is refused whole.
// TRLC-LINKS: REQ-BRD-015
func ParseUserCal(raw []byte) (*UserCal, error) {
	var u UserCal
	if err := json.Unmarshal(raw, &u); err != nil {
		return nil, fmt.Errorf("user calibration: %w", err)
	}
	if err := u.check(); err != nil {
		return nil, err
	}
	return &u, nil
}

// check validates u, reading its zero trim's detents.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) check() error {
	if err := u.checkZero(); err != nil {
		return err
	}
	if err := u.checkPoints(); err != nil {
		return err
	}
	if err := checkGainFactors("gain", u.Gain); err != nil {
		return err
	}
	if err := checkGainFactors("offset_scale", u.OffsetScale); err != nil {
		return err
	}
	return u.checkResponses()
}

// checkZero validates u.Zero and reads its detents.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) checkZero() error {
	if u.Zero == nil {
		return nil
	}
	b, err := json.Marshal(u.Zero)
	if err != nil {
		return err
	}
	z, err := parseZeroTrim(b)
	if err != nil {
		return fmt.Errorf("user calibration: %w", err)
	}
	u.Zero = z
	return nil
}

// checkPoints validates u.Points.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) checkPoints() error {
	for _, p := range u.Points {
		if p.Ch != 1 && p.Ch != 2 {
			return fmt.Errorf("user calibration: point: channel %d", p.Ch)
		}
		if _, ok := PlanVdiv(p.VdivV); !ok {
			return fmt.Errorf("user calibration: point: %g V/div is not a step", p.VdivV)
		}
		if k := p.TrueV / p.ReadV; p.ReadV == 0 || math.IsNaN(k) || k < userGainMin || k > userGainMax {
			return fmt.Errorf("user calibration: point: CH%d at %g V/div read %g V for %g V, outside %g to %g", p.Ch, p.VdivV, p.ReadV, p.TrueV, userGainMin, userGainMax)
		}
	}
	return nil
}

// checkGainFactors validates a named GainFactors table.
// TRLC-LINKS: REQ-BRD-015
func checkGainFactors(name string, g *GainFactors) error {
	if g == nil {
		return nil
	}
	if len(g.VdivV) != len(g.C1) || len(g.VdivV) != len(g.C2) {
		return fmt.Errorf("user calibration: %s: %d steps, %d/%d channel factors", name, len(g.VdivV), len(g.C1), len(g.C2))
	}
	for i, v := range g.VdivV {
		if _, ok := PlanVdiv(v); !ok {
			return fmt.Errorf("user calibration: %s: %g V/div is not a step", name, v)
		}
		for ch, k := range [2]float64{g.C1[i], g.C2[i]} {
			if !GainFactorOK(k) {
				return fmt.Errorf("user calibration: %s: CH%d at %g V/div is %g, outside %g to %g", name, ch+1, v, k, userGainMin, userGainMax)
			}
		}
	}
	return nil
}

// checkResponses validates u.Response.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) checkResponses() error {
	var seenResp [2]bool
	for _, r := range u.Response {
		if r.Ch != 1 && r.Ch != 2 {
			return fmt.Errorf("user calibration: response: channel %d", r.Ch)
		}
		if seenResp[r.Ch-1] {
			return fmt.Errorf("user calibration: response: more than one entry for CH%d", r.Ch)
		}
		seenResp[r.Ch-1] = true
		if r.Probe != 0 && !ProbeOK(r.Probe) {
			return fmt.Errorf("user calibration: response: CH%d probe %g is out of range", r.Ch, r.Probe)
		}
		if math.IsNaN(r.DfHz) || math.IsInf(r.DfHz, 0) || r.DfHz < ResponseMinDfHz || r.DfHz > ResponseMaxDfHz {
			return fmt.Errorf("user calibration: response: CH%d df_hz %g is outside %g to %g Hz", r.Ch, r.DfHz, ResponseMinDfHz, ResponseMaxDfHz)
		}
		if len(r.H) < ResponseMinPoints || len(r.H) > ResponseMaxPoints {
			return fmt.Errorf("user calibration: response: CH%d has %d points, outside %d to %d", r.Ch, len(r.H), ResponseMinPoints, ResponseMaxPoints)
		}
		for i, v := range r.H {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < ResponseMinH || v > ResponseMaxH {
				return fmt.Errorf("user calibration: response: CH%d h[%d] is %g, outside %g to %g", r.Ch, i, v, ResponseMinH, ResponseMaxH)
			}
		}
		if math.Abs(r.H[0]-1) > responseH0Tol {
			return fmt.Errorf("user calibration: response: CH%d h[0] is %g, want 1", r.Ch, r.H[0])
		}
		maxF3 := float64(len(r.H)-1) * r.DfHz
		if math.IsNaN(r.F3Hz) || math.IsInf(r.F3Hz, 0) || r.F3Hz < 0 || r.F3Hz > maxF3*(1+1e-9) {
			return fmt.Errorf("user calibration: response: CH%d f3_hz %g is invalid", r.Ch, r.F3Hz)
		}
		if math.IsNaN(r.SourceHz) || math.IsInf(r.SourceHz, 0) || r.SourceHz < 0 || r.SourceHz > responseMaxSourceHz {
			return fmt.Errorf("user calibration: response: CH%d source_hz %g is invalid", r.Ch, r.SourceHz)
		}
	}
	return nil
}

// syncDir puts a directory's entries on the medium.
var syncDir = fsguard.SyncDir

// LoadUserCal reads the user calibration at path: nil without one.
// TRLC-LINKS: REQ-BRD-015
func LoadUserCal(path string) (*UserCal, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file in the stick's ota/ directory the agent names
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("user calibration: %w", err)
	}
	return ParseUserCal(raw)
}

// SaveUserCal writes u as the user calibration at path (temporary file, fsync,
// settings.Replace, as the settings are written); nil u removes it.
// TRLC-LINKS: REQ-BRD-015
func SaveUserCal(path string, u *UserCal) error {
	if u == nil {
		if err := os.Remove(path); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		return syncDir(filepath.Dir(path)) // or a power cut brings it back
	}
	raw, err := json.MarshalIndent(u, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp) //nolint:gosec // G304: the stick's ota/ directory the agent names
	if err != nil {
		return err
	}
	if _, err = f.Write(append(raw, '\n')); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return settings.Replace(tmp, path)
}

// WithZeros is u (nil: empty) with both channels' zeros at vdiv
// set to c1 and c2 volts, other steps kept. A step's zero entry holds both
// channels: it replaces both built-in values there.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) WithZeros(vdiv, c1, c2 float64) (*UserCal, error) {
	out := u.clone()
	if out.Zero == nil {
		out.Zero = &ZeroTrim{}
	}
	z := out.Zero
	i := stepIndex(&z.VdivV, vdiv, &z.C1V, &z.C2V)
	z.C1V[i], z.C2V[i] = c1, c2
	return out, out.check()
}

// RangeVdiv is the V/div of the analog range the step at vdiv runs: its own,
// or 10 mV/div for the 2 and 5 mV/div steps, which are that range drawn larger.
// TRLC-LINKS: REQ-BRD-015, REQ-BRD-001
func RangeVdiv(vdiv float64) float64 {
	if idx, ok := PlanVdiv(vdiv); ok {
		return Detents[analogDetent(idx)].VdivV
	}
	return vdiv
}

// onRanges is g with one entry a range, at the range's V/div: of several
// steps' the range's own, which is the one applied (SetUserCal).
// TRLC-LINKS: REQ-BRD-015
func (g *GainFactors) onRanges() *GainFactors {
	out := &GainFactors{}
	for i, v := range g.VdivV {
		j := stepIndex(&out.VdivV, RangeVdiv(v), &out.C1, &out.C2)
		out.C1[j], out.C2[j] = g.C1[i], g.C2[i]
	}
	return out
}

// GainAt is u's gain factor for channel ch's readings at vdiv, its range's (1
// without one).
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) GainAt(ch int, vdiv float64) float64 {
	if u == nil || u.Gain == nil {
		return 1
	}
	g, want := u.Gain.onRanges(), RangeVdiv(vdiv)
	for i, v := range g.VdivV {
		if math.Abs(v-want) <= 1e-9*want {
			return [2]float64{g.C1[i], g.C2[i]}[ch&1]
		}
	}
	return 1
}

// WithGain is u (nil: empty) with channel ch's gain factor on the range of
// vdiv set to k, other ranges kept; the other channel's factor there stays (1
// if new). The steps of one range have one factor, the newest: a measurement
// at 2 mV/div is one of the 10 mV/div range.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) WithGain(ch int, vdiv, k float64) (*UserCal, error) {
	out := u.clone()
	if out.Gain == nil {
		out.Gain = &GainFactors{}
	}
	g := out.Gain.onRanges()
	out.Gain = g
	n := len(g.VdivV)
	i := stepIndex(&g.VdivV, RangeVdiv(vdiv), &g.C1, &g.C2)
	if len(g.VdivV) > n { // a new step: the other channel's factor is 1
		g.C1[i], g.C2[i] = 1, 1
	}
	if ch&1 == 0 {
		g.C1[i] = k
	} else {
		g.C2[i] = k
	}
	return out, out.check()
}

// WithoutZeros is u (nil: empty) without its zeros and offset scales
// (what the zero measurement measures): the built-in zero trim and offset
// slope at every step, its gain factors kept.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) WithoutZeros() *UserCal {
	out := u.clone()
	out.Zero, out.OffsetScale = nil, nil
	return out
}

// WithOffsetScales is u (nil: empty) with both channels' offset scales at
// vdiv set to c1 and c2 (at the factory gain), other steps kept.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) WithOffsetScales(vdiv, c1, c2 float64) (*UserCal, error) {
	out := u.clone()
	if out.OffsetScale == nil {
		out.OffsetScale = &GainFactors{}
	}
	g := out.OffsetScale
	i := stepIndex(&g.VdivV, vdiv, &g.C1, &g.C2)
	g.C1[i], g.C2[i] = c1, c2
	return out, out.check()
}

// WithPoint is u (nil: empty) with point p added and p's range's gain
// factor on p's channel the fit through that range's points: the factor k
// making k times the factory reading nearest the true volts in least
// squares, Σ true·read / Σ read².
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) WithPoint(p GainPoint) (*UserCal, error) {
	out := u.clone()
	out.Points = append(out.Points, p)
	var tr, rr float64
	for _, q := range out.Points {
		if q.Ch == p.Ch && sameRange(q.VdivV, p.VdivV) {
			tr += q.TrueV * q.ReadV
			rr += q.ReadV * q.ReadV
		}
	}
	if rr == 0 {
		return nil, fmt.Errorf("user calibration: point: CH%d read 0 V", p.Ch)
	}
	if err := out.check(); err != nil {
		return nil, err
	}
	return out.WithGain(p.Ch-1, p.VdivV, tr/rr)
}

// sameRange reports two steps on one analog range.
// TRLC-LINKS: REQ-BRD-015
func sameRange(a, b float64) bool {
	a, b = RangeVdiv(a), RangeVdiv(b)
	return math.Abs(a-b) <= 1e-9*b
}

// PointsAt is u's points on channel ch (1 or 2) on the range of vdiv.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) PointsAt(ch int, vdiv float64) []GainPoint {
	if u == nil {
		return nil
	}
	var out []GainPoint
	for _, q := range u.Points {
		if q.Ch == ch && sameRange(q.VdivV, vdiv) {
			out = append(out, q)
		}
	}
	return out
}

// WithResponse is u (nil: empty) with channel r.Ch's magnitude response set
// to r, replacing any previous entry for that channel and keeping the other
// channel's entry.
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) WithResponse(r ChannelResponse) (*UserCal, error) {
	out := u.clone()
	r.H = slices.Clone(r.H)
	replaced := false
	for i := range out.Response {
		if out.Response[i].Ch == r.Ch {
			out.Response[i] = r
			replaced = true
			break
		}
	}
	if !replaced {
		out.Response = append(out.Response, r)
		slices.SortFunc(out.Response, func(a, b ChannelResponse) int { return a.Ch - b.Ch })
	}
	if err := out.check(); err != nil {
		return nil, err
	}
	return out, nil
}

// ResponseFor is u's measured magnitude response for channel ch (1 or 2).
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) ResponseFor(ch int) (ChannelResponse, bool) {
	if u == nil {
		return ChannelResponse{}, false
	}
	for _, r := range u.Response {
		if r.Ch == ch {
			r.H = slices.Clone(r.H)
			return r, true
		}
	}
	return ChannelResponse{}, false
}

// stepIndex is vdiv's index in steps, inserting it (in order, zero values
// beside) when absent.
// TRLC-LINKS: REQ-BRD-015
func stepIndex(steps *[]float64, vdiv float64, a, b *[]float64) int {
	for i, v := range *steps {
		if math.Abs(v-vdiv) <= 1e-9*vdiv {
			return i
		}
	}
	i := sort.SearchFloat64s(*steps, vdiv)
	ins := func(s *[]float64, v float64) { *s = append((*s)[:i], append([]float64{v}, (*s)[i:]...)...) }
	ins(steps, vdiv)
	ins(a, 0)
	ins(b, 0)
	return i
}

// clone is a deep copy of g (nil: nil).
// TRLC-LINKS: REQ-BRD-015
func (g *GainFactors) clone() *GainFactors {
	if g == nil {
		return nil
	}
	return &GainFactors{VdivV: append([]float64(nil), g.VdivV...), C1: append([]float64(nil), g.C1...), C2: append([]float64(nil), g.C2...)}
}

// clone is a deep copy of u (nil: an empty calibration).
// TRLC-LINKS: REQ-BRD-015
func (u *UserCal) clone() *UserCal {
	out := &UserCal{}
	if u == nil {
		return out
	}
	out.Comment = u.Comment
	if u.Zero != nil {
		out.Zero = &ZeroTrim{
			Comment: u.Zero.Comment, VdivV: append([]float64(nil), u.Zero.VdivV...),
			C1V: append([]float64(nil), u.Zero.C1V...), C2V: append([]float64(nil), u.Zero.C2V...),
		}
	}
	out.Points = append([]GainPoint(nil), u.Points...)
	out.Gain, out.OffsetScale = u.Gain.clone(), u.OffsetScale.clone()
	if len(u.Response) > 0 {
		out.Response = make([]ChannelResponse, len(u.Response))
		for i, r := range u.Response {
			r.H = slices.Clone(r.H)
			out.Response[i] = r
		}
	}
	return out
}

// SetUserCal applies u (nil: none), read from file (the name the
// calibration source reports), over the factory calibration and the
// built-in zero trim base: u's zeros replace base's at the steps u names,
// u's gain factors multiply the file's trims at the ranges u names.
// Offsets already set are re-staged.
// TRLC-LINKS: REQ-BRD-007, REQ-BRD-015
func (f *FrontEnd) SetUserCal(u *UserCal, base *ZeroTrim, file string) {
	merged := &ZeroTrim{}
	if base != nil {
		merged = &ZeroTrim{
			VdivV: append([]float64(nil), base.VdivV...), C1V: append([]float64(nil), base.C1V...),
			C2V: append([]float64(nil), base.C2V...),
		}
	}
	var gain, off [2][numDetents]float64
	if u != nil && u.Zero != nil {
		for i, v := range u.Zero.VdivV {
			j := stepIndex(&merged.VdivV, v, &merged.C1V, &merged.C2V)
			merged.C1V[j], merged.C2V[j] = u.Zero.C1V[i], u.Zero.C2V[i]
		}
	}
	if u != nil && u.Gain != nil {
		for i, v := range u.Gain.VdivV {
			if idx, ok := PlanVdiv(v); ok {
				gain[0][analogDetent(idx)], gain[1][analogDetent(idx)] = u.Gain.C1[i], u.Gain.C2[i]
			}
		}
	}
	if u != nil && u.OffsetScale != nil {
		for i, v := range u.OffsetScale.VdivV {
			if idx, ok := PlanVdiv(v); ok {
				off[0][idx], off[1][idx] = u.OffsetScale.C1[i], u.OffsetScale.C2[i]
			}
		}
	}
	f.mu.Lock()
	f.userGain, f.userOff, f.userCal, f.userCalFile = gain, off, u.clone(), file
	if u == nil {
		f.userCal = nil
	}
	f.mu.Unlock()
	f.SetZeroTrim(merged)
}

// UserCal is the user calibration applied (nil: none).
// TRLC-LINKS: REQ-BRD-015
func (f *FrontEnd) UserCal() *UserCal {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.userCal == nil {
		return nil
	}
	return f.userCal.clone()
}

// ZeroTrimAt is channel ch's zero trim in use at vdiv (volts).
// TRLC-LINKS: REQ-BRD-007
func (f *FrontEnd) ZeroTrimAt(ch int, vdiv float64) float64 {
	idx, ok := PlanVdiv(vdiv)
	if !ok {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.zeroTrimV[ch&1][idx]
}

// UserGainAt is channel ch's user gain factor at vdiv (1 without one).
// TRLC-LINKS: REQ-BRD-015
func (f *FrontEnd) UserGainAt(ch int, vdiv float64) float64 {
	idx, ok := PlanVdiv(vdiv)
	if !ok {
		return 1
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.userGainLocked(ch, idx)
}

// userGainLocked is channel ch's user factor at detent idx; f.mu held.
// TRLC-LINKS: REQ-BRD-015
func (f *FrontEnd) userGainLocked(ch, idx int) float64 {
	if k := f.userGain[ch&1][analogDetent(idx)]; k > 0 {
		return k
	}
	return 1
}

// gainTrim is channel ch's whole gain trim at detent idx: the file's,
// times the user's factor.
// TRLC-LINKS: REQ-BRD-002, REQ-BRD-015
func (f *FrontEnd) gainTrim(ch, idx int) float64 {
	f.mu.Lock()
	k := f.userGainLocked(ch, idx)
	f.mu.Unlock()
	return f.tab.GainTrim(ch&1, analogDetent(idx)) * k
}
