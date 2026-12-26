// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package base

import (
	"bytes"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/pldm"
)

// encoder is what all payload types have in common.
type encoder interface {
	Encode(dst []byte) (int, error)
}

func commandSet(cmds ...uint8) (s CommandSet) {
	for _, c := range cmds {
		s.Add(c)
	}
	return s
}

func typeSet(types ...pldm.Type) (s TypeSet) {
	for _, typ := range types {
		s.Add(typ)
	}
	return s
}

// commandsPayload is a GetPLDMCommands response: completion code 0, commands
// 1 to 5 in byte 0 of the bit field and command FFh in byte 31.
func commandsPayload() []byte {
	b := make([]byte, 33)
	b[1], b[32] = 0x3E, 0x80
	return b
}

// parse wraps a Parse function so that tables can hold it. reencode returns
// what was parsed.
func parse[T any](f func([]byte) (T, error), reencode func(*T) encoder) func([]byte) (encoder, error) {
	return func(b []byte) (encoder, error) {
		v, err := f(b)
		return reencode(&v), err
	}
}

var (
	parseSetTID      = parse(ParseSetTIDRequest, func(v *SetTIDRequest) encoder { return *v })
	parseTID         = parse(ParseGetTIDResponse, func(v *GetTIDResponse) encoder { return *v })
	parseVersionReq  = parse(ParseGetPLDMVersionRequest, func(v *GetPLDMVersionRequest) encoder { return *v })
	parseVersionResp = parse(ParseGetPLDMVersionResponse, func(v *GetPLDMVersionResponse) encoder { return v })
	parseTypes       = parse(ParseGetPLDMTypesResponse, func(v *GetPLDMTypesResponse) encoder { return v })
	parseCommandsReq = parse(ParseGetPLDMCommandsRequest, func(v *GetPLDMCommandsRequest) encoder { return *v })
	parseCommands    = parse(ParseGetPLDMCommandsResponse, func(v *GetPLDMCommandsResponse) encoder { return v })
)

// Payloads generated with the encode functions of OpenBMC libpldm d83b4477,
// without the message header.
var payloadVectors = []struct {
	name  string
	b     []byte
	value encoder
	parse func([]byte) (encoder, error)
	// open is set if the payload ends with a field of any length.
	open bool
}{
	{name: "SetTID request", b: []byte{0x42}, value: SetTIDRequest{TID: 0x42}, parse: parseSetTID},
	{name: "GetTID response", b: []byte{0x00, 0x42}, value: GetTIDResponse{TID: 0x42}, parse: parseTID},
	{
		name:  "GetPLDMVersion request",
		b:     []byte{0x78, 0x56, 0x34, 0x12, 0x00, 0x04},
		value: GetPLDMVersionRequest{Handle: 0x12345678, Operation: GetNextPart, Type: pldm.TypeFRU},
		parse: parseVersionReq,
	},
	{
		name: "GetPLDMVersion response",
		b:    []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x05, 0x00, 0xF1, 0xF2, 0xF1, 0x4E, 0x87, 0x72, 0x79},
		value: &GetPLDMVersionResponse{
			Flag: StartAndEnd,
			Data: []byte{0x00, 0xF1, 0xF2, 0xF1, 0x4E, 0x87, 0x72, 0x79},
		},
		parse: parseVersionResp,
		open:  true,
	},
	{
		name: "GetPLDMTypes response",
		b:    []byte{0x00, 0x1D, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80},
		value: &GetPLDMTypesResponse{
			Types: typeSet(pldm.TypeBase, pldm.TypePlatform, pldm.TypeBIOS, pldm.TypeFRU, pldm.TypeOEM),
		},
		parse: parseTypes,
	},
	{
		name:  "GetPLDMCommands request",
		b:     []byte{0x00, 0x00, 0xF1, 0xF2, 0xF1},
		value: GetPLDMCommandsRequest{Type: pldm.TypeBase, Version: Version},
		parse: parseCommandsReq,
	},
	{
		name: "GetPLDMCommands response",
		b:    commandsPayload(),
		value: &GetPLDMCommandsResponse{
			Commands: commandSet(CmdSetTID, CmdGetTID, CmdGetPLDMVersion, CmdGetPLDMTypes, CmdGetPLDMCommands, 0xFF),
		},
		parse: parseCommands,
	},
}

func TestPayloads(t *testing.T) {
	for _, v := range payloadVectors {
		t.Run(v.name, func(t *testing.T) {
			dst := make([]byte, len(v.b)+1)
			n, err := v.value.Encode(dst)
			if err != nil || !bytes.Equal(dst[:n], v.b) {
				t.Fatalf("Encode() = % x, %v; want % x", dst[:n], err, v.b)
			}
			got, err := v.parse(v.b)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			clear(dst)
			if n, err := got.Encode(dst); err != nil || !bytes.Equal(dst[:n], v.b) {
				t.Errorf("parsed %+v, want %+v", got, v.value)
			}

			for n := range v.b {
				if n, err := v.value.Encode(make([]byte, n)); n != 0 || !errors.Is(err, pldm.ErrShortBuffer) {
					t.Errorf("Encode to a short buffer = %d, %v; want 0, ErrShortBuffer", n, err)
				}
				if v.open && n >= GetPLDMVersionResponseHeaderSize {
					continue
				}
				if _, err := v.parse(v.b[:n]); !errors.Is(err, ErrLength) {
					t.Errorf("parse of %d bytes: %v, want ErrLength", n, err)
				}
			}
			if _, err := v.parse(append(bytes.Clone(v.b), 0)); !v.open && !errors.Is(err, ErrLength) {
				t.Errorf("parse with a trailing byte: %v, want ErrLength", err)
			}
		})
	}
}

// A failed command has only a completion code, and what a responder adds
// after it is ignored (DSP0240 8.2).
func TestErrorResponses(t *testing.T) {
	const cc = InvalidPLDMType
	tests := []struct {
		name  string
		value encoder
		parse func([]byte) (encoder, error)
	}{
		{"GetTID", GetTIDResponse{CompletionCode: cc, TID: TIDReserved}, parseTID},
		{"GetPLDMVersion", &GetPLDMVersionResponse{CompletionCode: cc, Data: []byte{1}}, parseVersionResp},
		{"GetPLDMTypes", &GetPLDMTypesResponse{CompletionCode: cc, Types: typeSet(1)}, parseTypes},
		{"GetPLDMCommands", &GetPLDMCommandsResponse{CompletionCode: cc, Commands: commandSet(1)}, parseCommands},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dst [1]byte
			if n, err := tt.value.Encode(dst[:]); n != 1 || err != nil || dst[0] != 0x83 {
				t.Errorf("Encode() = %d, %v, % x; want 1, nil, 83", n, err, dst)
			}
			if _, err := tt.value.Encode(nil); !errors.Is(err, pldm.ErrShortBuffer) {
				t.Errorf("Encode(nil) = %v, want ErrShortBuffer", err)
			}
			for _, b := range [][]byte{{0x83}, {0x83, 0xAA, 0xBB}} {
				got, err := tt.parse(b)
				if err != nil {
					t.Fatalf("parse(% x): %v", b, err)
				}
				var again [64]byte
				if n, err := got.Encode(again[:]); n != 1 || err != nil || again[0] != 0x83 {
					t.Errorf("parse(% x) = %+v", b, got)
				}
			}
		})
	}
}

func TestEncodeErrors(t *testing.T) {
	tests := []struct {
		name    string
		value   encoder
		wantErr error
	}{
		{"SetTID unassigned", SetTIDRequest{TID: TIDUnassigned}, pldm.ErrFieldRange},
		{"SetTID reserved", SetTIDRequest{TID: TIDReserved}, pldm.ErrFieldRange},
		{"GetTID reserved", GetTIDResponse{TID: TIDReserved}, pldm.ErrFieldRange},
		{"GetTID unassigned", GetTIDResponse{TID: TIDUnassigned}, nil},
		{"version operation", GetPLDMVersionRequest{Operation: 2}, pldm.ErrFieldRange},
		{"version type", GetPLDMVersionRequest{Type: 0x40}, pldm.ErrFieldRange},
		{"version flag", &GetPLDMVersionResponse{Flag: 3}, ErrTransferFlag},
		{"commands type", GetPLDMCommandsRequest{Type: 0x40}, pldm.ErrFieldRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.value.Encode(make([]byte, 64)); !errors.Is(err, tt.wantErr) {
				t.Errorf("Encode() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// A responder needs to see bad request values to answer them.
func TestParseRequestKeepsBadValues(t *testing.T) {
	if r, err := ParseSetTIDRequest([]byte{0xFF}); err != nil || r.TID != TIDReserved {
		t.Errorf("SetTID: %+v, %v", r, err)
	}
	if r, err := ParseGetPLDMVersionRequest([]byte{0, 0, 0, 0, 2, 0x40}); err != nil || r.Operation != 2 || r.Type != 0x40 {
		t.Errorf("GetPLDMVersion: %+v, %v", r, err)
	}
	if r, err := ParseGetPLDMCommandsRequest([]byte{0x40, 0, 0, 0, 0}); err != nil || r.Type != 0x40 {
		t.Errorf("GetPLDMCommands: %+v, %v", r, err)
	}
}

// Transfer flags from DSP0240 1.2.1, Table 10.
func TestTransferFlags(t *testing.T) {
	last := map[TransferFlag]bool{1: false, 2: false, 4: true, 5: true}
	for i := range 256 {
		b := []byte{0, 0, 0, 0, 0, byte(i)}
		r, err := ParseGetPLDMVersionResponse(b)
		want, defined := last[TransferFlag(i)]
		if !defined {
			if !errors.Is(err, ErrTransferFlag) {
				t.Errorf("flag %d: %v, want ErrTransferFlag", i, err)
			}
			continue
		}
		if err != nil || r.Flag.Last() != want {
			t.Errorf("flag %d: Last() = %v, %v; want %v", i, r.Flag.Last(), err, want)
		}
	}
}

func TestSets(t *testing.T) {
	for i := range 256 {
		cmds := commandSet(uint8(i))
		types := typeSet(pldm.Type(i))
		for j := range 256 {
			if got := cmds.Has(uint8(j)); got != (i == j) {
				t.Fatalf("commands {%d}: Has(%d) = %v", i, j, got)
			}
			if got := types.Has(pldm.Type(j)); got != (i == j && i <= 63) {
				t.Fatalf("types {%d}: Has(%d) = %v", i, j, got)
			}
		}
	}
}

// The checksums were computed with pldm_edac_crc32 of OpenBMC libpldm d83b4477.
func TestVersionData(t *testing.T) {
	tests := []struct {
		name     string
		versions []pldm.Version
		b        []byte
	}{
		{"one", []pldm.Version{0xF1F2F100}, []byte{0x00, 0xF1, 0xF2, 0xF1, 0x4E, 0x87, 0x72, 0x79}},
		{
			"two", []pldm.Version{0xF1F2F100, 0xF1F1F000},
			[]byte{0x00, 0xF1, 0xF2, 0xF1, 0x00, 0xF0, 0xF1, 0xF1, 0x5D, 0x4E, 0xFC, 0xF8},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := make([]byte, 64)
			n, err := EncodeVersionData(dst, tt.versions...)
			if err != nil || !bytes.Equal(dst[:n], tt.b) {
				t.Fatalf("EncodeVersionData() = % x, %v; want % x", dst[:n], err, tt.b)
			}
			if _, err := EncodeVersionData(dst[:n-1], tt.versions...); !errors.Is(err, pldm.ErrShortBuffer) {
				t.Errorf("short buffer: %v, want ErrShortBuffer", err)
			}
			l, err := ParseVersionData(tt.b)
			if err != nil || l.Len() != len(tt.versions) {
				t.Fatalf("ParseVersionData() has %d versions, %v", l.Len(), err)
			}
			for i, v := range tt.versions {
				if l.At(i) != v {
					t.Errorf("At(%d) = %v, want %v", i, l.At(i), v)
				}
			}
			for bit := range len(tt.b) * 8 {
				bad := bytes.Clone(tt.b)
				bad[bit/8] ^= 1 << (bit % 8)
				if _, err := ParseVersionData(bad); !errors.Is(err, ErrChecksum) {
					t.Errorf("bit %d flipped: %v, want ErrChecksum", bit, err)
				}
			}
		})
	}
	for _, n := range []int{0, 4, 7, 9, 11} {
		if _, err := ParseVersionData(make([]byte, n)); !errors.Is(err, ErrLength) {
			t.Errorf("%d bytes: %v, want ErrLength", n, err)
		}
	}
	if _, err := EncodeVersionData(make([]byte, 64)); !errors.Is(err, pldm.ErrFieldRange) {
		t.Errorf("no versions: %v, want ErrFieldRange", err)
	}
}

func TestZeroAllocs(t *testing.T) {
	var dst [64]byte
	if n := testing.AllocsPerRun(100, func() {
		for i := range payloadVectors {
			v := &payloadVectors[i]
			if _, err := v.value.Encode(dst[:]); err != nil {
				panic(err)
			}
		}
		if _, err := ParseGetPLDMCommandsResponse(payloadVectors[6].b); err != nil {
			panic(err)
		}
		r, err := ParseGetPLDMVersionResponse(payloadVectors[3].b)
		if err != nil {
			panic(err)
		}
		if _, err := ParseVersionData(r.Data); err != nil {
			panic(err)
		}
		if _, err := EncodeVersionData(dst[:], Version); err != nil {
			panic(err)
		}
	}); n != 0 {
		t.Errorf("%v allocations, want 0", n)
	}
}

func FuzzPayloads(f *testing.F) {
	for i, v := range payloadVectors {
		f.Add(uint8(i), v.b)
	}
	f.Add(uint8(3), []byte{0x80})
	f.Fuzz(func(t *testing.T, which uint8, b []byte) {
		v := payloadVectors[int(which)%len(payloadVectors)]
		got, err := v.parse(b)
		if err != nil {
			return
		}
		dst := make([]byte, len(b))
		n, err := got.Encode(dst)
		if errors.Is(err, pldm.ErrFieldRange) {
			return // a reserved value, which the Parse functions let through
		}
		if err != nil || !bytes.Equal(dst[:n], b[:n]) {
			t.Fatalf("%s: % x became % x, %v", v.name, b, dst[:n], err)
		}
	})
}

func FuzzVersionData(f *testing.F) {
	f.Add(payloadVectors[3].b[GetPLDMVersionResponseHeaderSize:])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := ParseVersionData(b)
		if err != nil {
			return
		}
		versions := make([]pldm.Version, l.Len())
		for i := range versions {
			versions[i] = l.At(i)
		}
		dst := make([]byte, len(b))
		if n, err := EncodeVersionData(dst, versions...); err != nil || !bytes.Equal(dst[:n], b) {
			t.Fatalf("% x became % x, %v", b, dst[:n], err)
		}
	})
}
