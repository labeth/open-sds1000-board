package cal

// Checksum computes the word-0 value for a scrambled payload (tooling).
func Checksum(payload []byte) uint32 {
	return -byteSum(payload)
}
