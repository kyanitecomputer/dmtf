// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package fru encodes and parses the FRU Record Table of PLDM for FRU data,
// PLDM type 4, DMTF DSP0257 2.0.0 clause 10. The commands that transfer a
// table, FRU data items and FRU files are not implemented.
//
// A table is a list of records, and a record is a list of fields, such as the
// part number and the serial number of a board. In a transfer, padding and a
// CRC-32 follow the records (Table 6). [EncodeTable] adds them, and
// [ParseTable] checks them on the joined parts of a complete transfer.
//
// DSP0257 1.0.0 has the same table format, but other commands to transfer it.
package fru

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"iter"
	"math"

	"src.kyanite.computer/dmtf/pldm"
)

// RecordType says what the field types of a record mean (Table 3).
type RecordType uint8

// Record types. The others are reserved.
const (
	RecordGeneral RecordType = 1
	RecordOEM     RecordType = 254
)

// Encoding is the encoding of all strings in a record (Table 1).
type Encoding uint8

// Encodings. The others are reserved.
const (
	EncodingUnspecified Encoding = 0
	EncodingASCII       Encoding = 1
	EncodingUTF8        Encoding = 2
	EncodingUTF16       Encoding = 3
	EncodingUTF16LE     Encoding = 4
	EncodingUTF16BE     Encoding = 5
)

// FieldType is the type of a field. Its meaning depends on the type of the
// record.
type FieldType uint8

// Field types of a [RecordGeneral] (Table 4). The values are strings unless
// noted otherwise.
const (
	FieldChassisType            FieldType = 1
	FieldModel                  FieldType = 2
	FieldPartNumber             FieldType = 3
	FieldSerialNumber           FieldType = 4
	FieldManufacturer           FieldType = 5
	FieldManufactureDate        FieldType = 6 // timestamp104, 13 bytes
	FieldVendor                 FieldType = 7
	FieldName                   FieldType = 8
	FieldSKU                    FieldType = 9
	FieldVersion                FieldType = 10
	FieldAssetTag               FieldType = 11
	FieldDescription            FieldType = 12
	FieldEngineeringChangeLevel FieldType = 13
	FieldOtherInformation       FieldType = 14
	FieldVendorIANA             FieldType = 15 // uint32, little endian
	FieldSparePartNumber        FieldType = 16
)

// FieldOEMVendorIANA is the field that each [RecordOEM] has to contain, a
// little-endian uint32 (Table 5). The vendor defines types 2 to 254.
const FieldOEMVendorIANA FieldType = 1

const (
	recordHeaderSize = 5
	fieldHeaderSize  = 2
	maxPad           = 3
	checksumSize     = 4
)

var (
	// ErrLength is returned for a table that ends within a record or its
	// checksum, has no records, or is not padded to a multiple of 4 bytes.
	ErrLength = errors.New("pldm/fru: wrong table length")

	// ErrPad is returned for a table with a pad byte that is not zero.
	ErrPad = errors.New("pldm/fru: pad byte is not zero")

	// ErrChecksum is returned for a table with a wrong checksum.
	ErrChecksum = errors.New("pldm/fru: wrong table checksum")
)

// Field is one field of a record. An empty value means that the field is not
// used.
type Field struct {
	Type  FieldType
	Value []byte // at most 255 bytes, strings without a terminator
}

// Record is a record to encode.
type Record struct {
	// SetID identifies the FRU that the record is about. Zero is reserved: it
	// selects all sets in a request.
	SetID    uint16
	Type     RecordType
	Encoding Encoding
	Fields   []Field // at most 255
}

func (r *Record) size() int {
	n := recordHeaderSize
	for i := range r.Fields {
		n += fieldHeaderSize + len(r.Fields[i].Value)
	}
	return n
}

func (r *Record) validate() error {
	if r.SetID == 0 || r.Type == 0 || len(r.Fields) > math.MaxUint8 {
		return pldm.ErrFieldRange
	}
	for i := range r.Fields {
		if r.Fields[i].Type == 0 || len(r.Fields[i].Value) > math.MaxUint8 {
			return pldm.ErrFieldRange
		}
	}
	return nil
}

func (r *Record) put(b []byte) int {
	binary.LittleEndian.PutUint16(b, r.SetID)
	b[2] = byte(r.Type)
	b[3] = byte(len(r.Fields))
	b[4] = byte(r.Encoding)
	n := recordHeaderSize
	for i := range r.Fields {
		f := &r.Fields[i]
		b[n] = byte(f.Type)
		b[n+1] = byte(len(f.Value))
		n += fieldHeaderSize
		n += copy(b[n:], f.Value)
	}
	return n
}

// TableSize returns the size of the table that [EncodeTable] writes for
// records.
func TableSize(records ...Record) int {
	n := 0
	for i := range records {
		n += records[i].size()
	}
	return n + padSize(n) + checksumSize
}

func padSize(n int) int { return -n & maxPad }

// EncodeTable writes a table of records with its padding and checksum to dst
// and returns its size. It returns [pldm.ErrFieldRange] if there are no
// records, a set ID or type is zero, or there are too many or too long fields,
// and [pldm.ErrShortBuffer] if dst is too small.
//
// The caller has to put the records of a set next to each other, and the
// vendor IANA into each [RecordOEM].
func EncodeTable(dst []byte, records ...Record) (int, error) {
	if len(records) == 0 {
		return 0, pldm.ErrFieldRange
	}
	for i := range records {
		if err := records[i].validate(); err != nil {
			return 0, err
		}
	}
	size := TableSize(records...)
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	n := 0
	for i := range records {
		n += records[i].put(dst[n:])
	}
	sum := size - checksumSize
	clear(dst[n:sum])
	binary.LittleEndian.PutUint32(dst[sum:], crc32.ChecksumIEEE(dst[:sum]))
	return size, nil
}

// Table is a read-only view of the records in a checked table. It borrows the
// slice given to [ParseTable]. The zero value is empty.
type Table struct {
	b []byte // whole records only
}

// ParseTable returns the records in b, a complete table with its padding and
// checksum. It returns ErrChecksum, ErrLength or ErrPad for a table that is
// damaged or malformed.
//
// It checks the structure only: reserved types and encodings, the order of the
// records and the length and content of the values are up to the caller.
func ParseTable(b []byte) (Table, error) {
	if len(b) < recordHeaderSize+checksumSize || len(b)%4 != 0 {
		return Table{}, ErrLength
	}
	sum := len(b) - checksumSize
	if crc32.ChecksumIEEE(b[:sum]) != binary.LittleEndian.Uint32(b[sum:]) {
		return Table{}, ErrChecksum
	}
	// A record is longer than the padding, so what is left when no record
	// fits is the padding.
	n := 0
	for sum-n > maxPad {
		size, ok := recordSize(b[n:sum])
		if !ok {
			return Table{}, ErrLength
		}
		n += size
	}
	for _, pad := range b[n:sum] {
		if pad != 0 {
			return Table{}, ErrPad
		}
	}
	return Table{b: b[:n]}, nil
}

// recordSize returns the size of the record at the start of b, or false if b
// ends before the record does.
func recordSize(b []byte) (int, bool) {
	if len(b) < recordHeaderSize {
		return 0, false
	}
	n := recordHeaderSize
	for range b[3] {
		if len(b)-n < fieldHeaderSize {
			return 0, false
		}
		n += fieldHeaderSize + int(b[n+1])
		if n > len(b) {
			return 0, false
		}
	}
	return n, true
}

// Records returns the records in the order of the table.
func (t Table) Records() iter.Seq[RecordView] {
	return func(yield func(RecordView) bool) {
		for b := t.b; len(b) > 0; {
			n, ok := recordSize(b)
			if !ok || !yield(RecordView{b: b[:n]}) {
				return
			}
			b = b[n:]
		}
	}
}

// RecordView is a read-only view of a record in a [Table]. Only use one that
// [Table.Records] returned: the methods of the zero value panic.
type RecordView struct {
	b []byte
}

// SetID returns the identifier of the FRU that the record is about.
func (r RecordView) SetID() uint16 { return binary.LittleEndian.Uint16(r.b) }

// Type returns the record type.
func (r RecordView) Type() RecordType { return RecordType(r.b[2]) }

// Encoding returns the encoding of the strings in the record.
func (r RecordView) Encoding() Encoding { return Encoding(r.b[4]) }

// Fields returns the fields in the order of the record. Their values alias the
// slice given to [ParseTable].
func (r RecordView) Fields() iter.Seq[Field] {
	return func(yield func(Field) bool) {
		for b := r.b[recordHeaderSize:]; len(b) > 0; {
			end := fieldHeaderSize + int(b[1])
			if !yield(Field{Type: FieldType(b[0]), Value: b[fieldHeaderSize:end:end]}) {
				return
			}
			b = b[end:]
		}
	}
}
