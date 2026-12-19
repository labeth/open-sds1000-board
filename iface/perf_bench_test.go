// ENGMODEL-OWNER-UNIT: FU-BRD-IFACE

package iface

import "testing"

// TRLC-LINKS: REQ-BRD-011
func BenchmarkBySel(b *testing.B) {
	last := registers[len(registers)-1]
	for b.Loop() {
		if _, ok := BySel(last.Sel); !ok {
			b.Fatal("missing")
		}
		if _, ok := ByName(last.Name); !ok {
			b.Fatal("missing")
		}
	}
}
