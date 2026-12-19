//go:build !arm

// ENGMODEL-OWNER-UNIT: FU-BRD-LCD

package lcd

// TRLC-LINKS: REQ-BRD-003
func copyPage(dst, src []byte) {
	copy(dst, src)
}
