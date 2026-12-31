// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package fru

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"slices"
	"testing"

	"src.kyanite.computer/dmtf/pldm"
)

// The sample table of DSP0257 2.0.0, Table 14, generated with
// encode_fru_record and pldm_edac_crc32 of OpenBMC libpldm d83b4477.
var (
	sampleRecords = []Record{
		{SetID: 1030, Type: RecordGeneral, Encoding: EncodingASCII, Fields: []Field{
			{FieldPartNumber, []byte("123456")},
			{FieldSerialNumber, []byte("SN12345")},
		}},
		{SetID: 2040, Type: RecordGeneral, Encoding: EncodingASCII, Fields: []Field{
			{FieldPartNumber, []byte("345678")},
			{FieldSerialNumber, []byte("SN34567")},
		}},
		{SetID: 2040, Type: RecordOEM, Encoding: EncodingASCII, Fields: []Field{
			{FieldOEMVendorIANA, []byte{0x9C, 0x01, 0x00, 0x00}},
			{2, []byte("Fusion")},
		}},
	}
	sampleTable = []byte{
		0x06, 0x04, 0x01, 0x02, 0x01, 0x03, 0x06, 0x31, 0x32, 0x33, 0x34, 0x35,
		0x36, 0x04, 0x07, 0x53, 0x4E, 0x31, 0x32, 0x33, 0x34, 0x35, 0xF8, 0x07,
		0x01, 0x02, 0x01, 0x03, 0x06, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x04,
		0x07, 0x53, 0x4E, 0x33, 0x34, 0x35, 0x36, 0x37, 0xF8, 0x07, 0xFE, 0x02,
		0x01, 0x01, 0x04, 0x9C, 0x01, 0x00, 0x00, 0x02, 0x06, 0x46, 0x75, 0x73,
		0x69, 0x6F, 0x6E, 0x00, 0x80, 0x28, 0x4B, 0x49,
	}
)

// withChecksum returns b followed by its CRC-32.
func withChecksum(b ...byte) []byte {
	return binary.LittleEndian.AppendUint32(bytes.Clone(b), crc32.ChecksumIEEE(b))
}

func collect(t Table) []Record {
	var records []Record
	for v := range t.Records() {
		records = append(records, Record{
			SetID: v.SetID(), Type: v.Type(), Encoding: v.Encoding(),
			Fields: slices.Collect(v.Fields()),
		})
	}
	return records
}

func equal(a, b []Record) bool {
	return slices.EqualFunc(a, b, func(a, b Record) bool {
		return a.SetID == b.SetID && a.Type == b.Type && a.Encoding == b.Encoding &&
			slices.EqualFunc(a.Fields, b.Fields, func(a, b Field) bool {
				return a.Type == b.Type && bytes.Equal(a.Value, b.Value)
			})
	})
}

func TestSampleTable(t *testing.T) {
	if n := TableSize(sampleRecords...); n != len(sampleTable) {
		t.Errorf("TableSize() = %d, want %d", n, len(sampleTable))
	}
	// The pad byte has to be written, not left as it was.
	dst := bytes.Repeat([]byte{0xFF}, len(sampleTable)+1)
	n, err := EncodeTable(dst, sampleRecords...)
	if err != nil || !bytes.Equal(dst[:n], sampleTable) {
		t.Errorf("EncodeTable() = % x, %v; want % x", dst[:n], err, sampleTable)
	}
	if dst[len(sampleTable)] != 0xFF {
		t.Error("EncodeTable wrote past the table")
	}
	if _, err := EncodeTable(dst[:len(sampleTable)-1], sampleRecords...); !errors.Is(err, pldm.ErrShortBuffer) {
		t.Errorf("short buffer: %v, want ErrShortBuffer", err)
	}
	table, err := ParseTable(sampleTable)
	if err != nil {
		t.Fatal(err)
	}
	if got := collect(table); !equal(got, sampleRecords) {
		t.Errorf("parsed %+v, want %+v", got, sampleRecords)
	}
}

func TestPadding(t *testing.T) {
	for n := range 9 {
		want := []Record{{SetID: 1, Type: RecordGeneral, Fields: []Field{{FieldName, make([]byte, n)}}}}
		b := make([]byte, TableSize(want...))
		size, err := EncodeTable(b, want...)
		// 5 bytes of record header and 2 of field header, rounded up.
		if err != nil || size != (7+n+3)/4*4+4 {
			t.Errorf("value of %d bytes: size %d, %v", n, size, err)
		}
		table, err := ParseTable(b)
		if err != nil {
			t.Errorf("value of %d bytes: %v", n, err)
		} else if got := collect(table); !equal(got, want) {
			t.Errorf("value of %d bytes: parsed %+v", n, got)
		}
	}
}

func TestLimits(t *testing.T) {
	value := make([]byte, 256)
	fields := make([]Field, 256)
	for i := range fields {
		fields[i] = Field{FieldName, value[:255]}
	}
	biggest := Record{SetID: 0xFFFF, Type: 0xFF, Encoding: 0xFF, Fields: fields[:255]}
	b := make([]byte, TableSize(biggest))
	if _, err := EncodeTable(b, biggest); err != nil {
		t.Fatal(err)
	}
	if table, err := ParseTable(b); err != nil || !equal(collect(table), []Record{biggest}) {
		t.Errorf("biggest record does not survive a round trip: %v", err)
	}

	tests := []struct {
		name    string
		records []Record
	}{
		{"no records", nil},
		{"set ID 0", []Record{{Type: RecordGeneral}}},
		{"record type 0", []Record{{SetID: 1}}},
		{"field type 0", []Record{{SetID: 1, Type: RecordGeneral, Fields: []Field{{0, nil}}}}},
		{"256 fields", []Record{{SetID: 1, Type: RecordGeneral, Fields: fields}}},
		{"256 byte value", []Record{{SetID: 1, Type: RecordGeneral, Fields: []Field{{FieldName, value}}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := EncodeTable(make([]byte, 1<<17), tt.records...); !errors.Is(err, pldm.ErrFieldRange) {
				t.Errorf("got %v, want ErrFieldRange", err)
			}
		})
	}
}

func TestParseTableErrors(t *testing.T) {
	tests := []struct {
		name string
		b    []byte
		want error
	}{
		{"empty", nil, ErrLength},
		{"checksum only", withChecksum(), ErrLength},
		{"no records", withChecksum(0, 0, 0, 0), ErrLength},
		{"record header cut off", withChecksum(1, 0, 1, 0), ErrLength},
		{"second header cut off", withChecksum(1, 0, 1, 1, 1, 3, 1, 'x', 2, 0, 1, 0), ErrLength},
		{"field missing", withChecksum(1, 0, 1, 2, 1, 3, 1, 'x'), ErrLength},
		{"field header cut off", withChecksum(1, 0, 1, 2, 1, 3, 0, 4), ErrLength},
		{"value cut off", withChecksum(1, 0, 1, 1, 1, 3, 2, 'x'), ErrLength},
		{"4 pad bytes", withChecksum(1, 0, 1, 1, 1, 3, 1, 'x', 0, 0, 0, 0), ErrLength},
		{"not padded", withChecksum(1, 0, 1, 1, 1, 3, 0), ErrLength},
		{"pad not zero", withChecksum(1, 0, 1, 1, 1, 3, 0, 1), ErrPad},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseTable(tt.b); !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
	for n := range sampleTable {
		if _, err := ParseTable(sampleTable[:n]); err == nil {
			t.Errorf("table cut to %d bytes was accepted", n)
		}
	}
	for i := range sampleTable {
		b := bytes.Clone(sampleTable)
		b[i] ^= 0x10
		if _, err := ParseTable(b); !errors.Is(err, ErrChecksum) {
			t.Errorf("byte %d damaged: %v, want ErrChecksum", i, err)
		}
	}
}

func TestStopEarly(t *testing.T) {
	table, err := ParseTable(sampleTable)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for r := range table.Records() {
		for range r.Fields() {
			n++
			break
		}
		break
	}
	if n != 1 {
		t.Errorf("saw %d fields, want 1", n)
	}
	for range (Table{}).Records() {
		t.Error("the zero Table has a record")
	}
}

func TestAllocations(t *testing.T) {
	dst := make([]byte, len(sampleTable))
	size := 0
	if n := testing.AllocsPerRun(100, func() {
		if _, err := EncodeTable(dst, sampleRecords...); err != nil {
			t.Fatal(err)
		}
		table, err := ParseTable(dst)
		if err != nil {
			t.Fatal(err)
		}
		for r := range table.Records() {
			for f := range r.Fields() {
				size += len(f.Value)
			}
		}
	}); n != 0 {
		t.Errorf("%v allocations, want 0", n)
	}
}

func FuzzTable(f *testing.F) {
	f.Add(sampleTable[:len(sampleTable)-checksumSize])
	f.Add([]byte{1, 0, 1, 1, 1, 3, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		b = withChecksum(b...)
		table, err := ParseTable(b)
		if err != nil {
			return
		}
		records := collect(table)
		dst := make([]byte, TableSize(records...))
		n, err := EncodeTable(dst, records...)
		if errors.Is(err, pldm.ErrFieldRange) {
			return // reserved values are parsed but not encoded
		}
		if err != nil || !bytes.Equal(dst[:n], b) {
			t.Fatalf("% x encodes as % x, %v", b, dst[:n], err)
		}
	})
}
