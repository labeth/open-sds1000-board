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
	"time"
)

// HTTPScope is a Scope over a scope's web API at Base ("http://127.0.0.1:8080"):
// the settings rows (/api/sheets, /api/sheets/set) and the record
// (/api/record.bin).
type HTTPScope struct {
	Base   string
	Client *http.Client // nil: a client with a 15 s timeout
}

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
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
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
