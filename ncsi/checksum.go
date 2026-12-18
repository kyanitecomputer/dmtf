// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

// Checksum returns the checksum compensation value for b, the header and the
// payload of a control packet with its padding (DSP0222 8.2.2.3): the two's
// complement of the sum of b as 16-bit big-endian words. A trailing odd byte
// counts as the high byte of a word.
//
// Adding the result to the sum of the same bytes gives 0 modulo 2^32, which
// is how a receiver verifies a packet.
func Checksum(b []byte) uint32 {
	var sum uint32
	for ; len(b) >= 2; b = b[2:] {
		sum += uint32(b[0])<<8 | uint32(b[1])
	}
	if len(b) == 1 {
		sum += uint32(b[0]) << 8
	}
	return -sum
}

// verifyChecksum checks the checksum field of the packet in b, which holds
// header and payload of n bytes. A zero field means the sender did not
// compute one and is accepted (8.2.2.3).
func verifyChecksum(b []byte, n int) error {
	got, ok := checksumField(b, n)
	if !ok {
		return ErrShort
	}
	if got == 0 {
		return nil
	}
	if Checksum(b[:HeaderSize+padded(n)]) != got {
		return ErrChecksum
	}
	return nil
}
