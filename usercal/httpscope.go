// ENGMODEL-OWNER-UNIT: FU-BRD-ANALOG

package usercal

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

// HTTPScope is a Scope over a scope's web API at Base ("http://127.0.0.1:8080"):
// the settings rows (/api/sheets, /api/sheets/set), the record
// (/api/record.bin) and full-rate raw frames (/api/frame.bin?raw=1&lease=raw).
type HTTPScope struct {
	Base   string
	Client *http.Client // nil: a client with a 15 s timeout
}

// RawRecordWait bounds how long HTTPScope.RawRecord retries unchanged replies
// before giving up.
var RawRecordWait = 6 * time.Second

var _ Scope = HTTPScope{}

// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) client() *http.Client {
	if h.Client != nil {
		return h.Client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// do runs a request and returns its body; a status beyond 2xx is an error
// with the body's text.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.Base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := h.client().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s %s: %s: %s", method, path, res.Status, bytes.TrimSpace(out))
	}
	return out, nil
}

// Row is a settings row's text.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) Row(ctx context.Context, id string) (string, error) {
	b, err := h.do(ctx, http.MethodGet, "/api/sheets", nil)
	if err != nil {
		return "", err
	}
	var m struct {
		Tabs []struct {
			Rows []struct {
				ID   string
				Text string
			}
		}
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	for _, t := range m.Tabs {
		for _, r := range t.Rows {
			if r.ID == id {
				return r.Text, nil
			}
		}
	}
	return "", fmt.Errorf("no settings row %s", id)
}

// set posts a row change and reads its result's error.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) set(ctx context.Context, body map[string]any) error {
	b, err := h.do(ctx, http.MethodPost, "/api/sheets/set", body)
	if err != nil {
		return err
	}
	var r struct {
		Error string
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	if r.Error != "" {
		return fmt.Errorf("%v: %s", body["row"], r.Error)
	}
	return nil
}

// SetRow sets a row by its text.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) SetRow(ctx context.Context, id, text string) error {
	return h.set(ctx, map[string]any{"row": id, "text": text})
}

// SetValue sets a row by number.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) SetValue(ctx context.Context, id string, v float64) error {
	return h.set(ctx, map[string]any{"row": id, "value": v})
}

// Record is a record taken after the call, at any sample interval.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) Record(ctx context.Context) (codes [2][]uint8, vpc, off [2]float64, err error) {
	b, err := h.do(ctx, http.MethodGet, "/api/record.bin?sample_s=1&wait_ms=4000", nil)
	if err != nil {
		return codes, vpc, off, err
	}
	if len(b) < 4 {
		return codes, vpc, off, errors.New("record: short reply")
	}
	n := int(binary.LittleEndian.Uint32(b))
	if 4+n > len(b) {
		return codes, vpc, off, errors.New("record: short header")
	}
	var hdr struct {
		N          int
		Vpc1, Vpc2 float64
		Off1       float64 `json:"off1_v"`
		Off2       float64 `json:"off2_v"`
		Chans      []int
		Err        string
	}
	if err := json.Unmarshal(b[4:4+n], &hdr); err != nil {
		return codes, vpc, off, err
	}
	if hdr.Err != "" {
		return codes, vpc, off, errors.New(hdr.Err)
	}
	if len(hdr.Chans) != 0 && (len(hdr.Chans) != 2 || hdr.Chans[0] != 0 || hdr.Chans[1] != 1) {
		return codes, vpc, off, fmt.Errorf("record: channels %v, want both", hdr.Chans)
	}
	d := b[4+n:]
	if len(d) < 2*hdr.N {
		return codes, vpc, off, errors.New("record: short data")
	}
	codes = [2][]uint8{d[:hdr.N], d[hdr.N : 2*hdr.N]}
	return codes, [2]float64{hdr.Vpc1, hdr.Vpc2}, [2]float64{hdr.Off1, hdr.Off2}, nil
}

// RawRecord takes one channel's un-windowed raw frame over /api/frame.bin
// (raw=1&lease=raw) in DSF2 wire layout, preserving Q8.8 fractional bits when
// the scope sends u16 precision words.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) RawRecord(ctx context.Context, ch int, afterSeq uint64) (RawRecord, error) {
	if ch != 0 && ch != 1 {
		return RawRecord{}, fmt.Errorf("raw record: channel %d, want 0 or 1", ch)
	}
	deadline := time.Now().Add(RawRecordWait)
	path := fmt.Sprintf("/api/frame.bin?raw=1&lease=raw&since=%d&waitms=2000", afterSeq)
	for {
		b, err := h.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return RawRecord{}, err
		}
		rec, unchanged, err := decodeDSF2Raw(b, ch, afterSeq)
		if err != nil {
			return RawRecord{}, err
		}
		if !unchanged {
			return rec, nil
		}
		if time.Now().After(deadline) {
			return RawRecord{}, errors.New("raw record: no new frame came in time")
		}
		select {
		case <-ctx.Done():
			return RawRecord{}, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// EndRawLease releases the raw-record lease held by RawRecord calls so the
// scope resumes live display frames immediately.
// TRLC-LINKS: REQ-BRD-015
func (h HTTPScope) EndRawLease(ctx context.Context) error {
	_, err := h.do(ctx, http.MethodGet, "/api/frame.bin?lease=raw&end=1", nil)
	return err
}

// decodeDSF2Raw parses one DSF2 binary frame reply and extracts channel ch's
// un-windowed samples onto the 0..255 code scale.
// TRLC-LINKS: REQ-BRD-015
func decodeDSF2Raw(b []byte, ch int, afterSeq uint64) (rec RawRecord, unchanged bool, err error) {
	if len(b) < 8 || string(b[:4]) != "DSF2" {
		return rec, false, errors.New("raw record: bad frame header")
	}
	hlenU := uint64(binary.LittleEndian.Uint32(b[4:8]))
	if hlenU == 0 || hlenU > uint64(len(b)) {
		return rec, false, errors.New("raw record: short header")
	}
	hlen := int(hlenU) //nolint:gosec // G115: checked above to be at most len(b)
	startU := (8 + hlenU + 7) &^ 7
	if startU > uint64(len(b)) {
		return rec, false, errors.New("raw record: short header")
	}
	start := int(startU) //nolint:gosec // G115: checked above to be at most len(b)
	var hdr struct {
		Seq       uint64   `json:"seq"`
		Unchanged bool     `json:"unchanged"`
		Content   string   `json:"content"`
		Flags     []string `json:"flags"`
		SampleS   float64  `json:"sample_s"`
		AcqDecim  int      `json:"acq_decim"`
		Traces    []struct {
			Ch  int `json:"ch"`
			Fmt struct {
				Bits    uint8  `json:"bits"`
				Storage string `json:"storage"`
				Frac    uint8  `json:"frac"`
			} `json:"fmt"`
		} `json:"traces"`
		Segs []struct {
			Ch      int    `json:"ch"`
			Role    string `json:"role"`
			Storage string `json:"storage"`
			N       int    `json:"n"`
			At      int    `json:"at"`
		} `json:"segs"`
	}
	if err := json.Unmarshal(b[8:8+hlen], &hdr); err != nil {
		return rec, false, fmt.Errorf("raw record: header: %w", err)
	}
	if hdr.Unchanged || hdr.Seq == 0 || (afterSeq != 0 && hdr.Seq == afterSeq) {
		return rec, true, nil
	}
	segIdx := -1
	for i, sg := range hdr.Segs {
		if sg.Ch != ch {
			continue
		}
		if sg.Role == "raw" {
			segIdx = i
			break
		}
		if sg.Role == "codes" && segIdx < 0 {
			segIdx = i
		}
	}
	if segIdx < 0 {
		return rec, false, fmt.Errorf("raw record: no samples for CH%d", ch+1)
	}
	sg := hdr.Segs[segIdx]
	bits, frac := uint8(8), uint8(0)
	for _, tr := range hdr.Traces {
		if tr.Ch == ch {
			if tr.Fmt.Bits > 0 {
				bits = tr.Fmt.Bits
			}
			frac = tr.Fmt.Frac
			break
		}
	}
	wordBytes := 1
	switch sg.Storage {
	case "u8":
	case "u16":
		wordBytes = 2
	default:
		return rec, false, fmt.Errorf("raw record: unsupported storage %q", sg.Storage)
	}
	if sg.N <= 0 || sg.At < 0 || start+sg.At+sg.N*wordBytes > len(b) {
		return rec, false, errors.New("raw record: short payload")
	}
	shift := uint(frac)
	if bits > 8 {
		shift += uint(bits - 8)
	}
	if shift > 24 {
		return rec, false, fmt.Errorf("raw record: invalid code format (bits=%d, frac=%d)", bits, frac)
	}
	scale := 1.0 / float64(uint64(1)<<shift)
	payload := b[start+sg.At : start+sg.At+sg.N*wordBytes]
	samples := make([]float64, sg.N)
	if wordBytes == 1 {
		for i, v := range payload {
			samples[i] = float64(v) * scale
		}
	} else {
		for i := range sg.N {
			samples[i] = float64(binary.LittleEndian.Uint16(payload[2*i:])) * scale
		}
	}
	fullRate := hdr.Content == "raw-full-rate" && hdr.SampleS > 0 && hdr.AcqDecim <= 1 && !slices.Contains(hdr.Flags, "envelope")
	return RawRecord{
		Seq:      hdr.Seq,
		Samples:  samples,
		SampleS:  hdr.SampleS,
		FullRate: fullRate,
	}, false, nil
}
