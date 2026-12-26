// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

import (
	"fmt"
	"unicode"
)

// Version is a version in the ver32 encoding (DSP0240 2.7): from the most
// significant byte down the major, minor and update numbers in BCD and an
// alpha character. It is a little-endian field in messages.
type Version uint32

// NoVersion is the ver32 value of an object without a specific version.
const NoVersion Version = 0xFFFFFFFF

// noUpdate in the update byte says that the version has no update number.
const noUpdate = 0xFF

// String returns the version as DSP0240 2.7 displays it, such as "3.7.10a",
// "none" for [NoVersion], or the value in hexadecimal if it is not a valid
// ver32.
func (v Version) String() string {
	if v == NoVersion {
		return "none"
	}
	major, okMajor := bcd(uint8(v >> 24))
	minor, okMinor := bcd(uint8(v >> 16))
	update, okUpdate := "", true
	if u := uint8(v >> 8); u != noUpdate {
		update, okUpdate = bcd(u)
		update = "." + update
	}
	// A peer chooses the alpha byte, so it must not get a control character
	// into a log.
	alpha, okAlpha := "", true
	if c := rune(uint8(v)); c != 0 {
		alpha, okAlpha = string(c), unicode.IsLetter(c) || unicode.IsDigit(c)
	}
	if !okMajor || !okMinor || !okUpdate || !okAlpha {
		return fmt.Sprintf("Version(0x%08x)", uint32(v))
	}
	return major + "." + minor + update + alpha
}

// bcd returns the digits of a ver32 number, one digit if the high nibble is
// 0xF, or false if b is not BCD.
func bcd(b uint8) (string, bool) {
	hi, lo := b>>4, b&0x0F
	if lo > 9 || hi > 9 && hi != 0x0F {
		return "", false
	}
	if hi == 0x0F {
		return string([]byte{'0' + lo}), true
	}
	return string([]byte{'0' + hi, '0' + lo}), true
}
