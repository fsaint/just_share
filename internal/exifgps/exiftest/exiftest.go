// Package exiftest builds small photos carrying EXIF (optionally with GPS) for tests.
package exiftest

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
)

// Lat is the GPSLatitude value written by TIFF: 37/1, 46/1, 2989/100.
var Lat = [6]uint32{37, 1, 46, 1, 2989, 100}

// LatBytes is how Lat appears in a TIFF of the given byte order.
func LatBytes(o binary.ByteOrder) []byte {
	b := make([]byte, 24)
	for i, v := range Lat {
		o.PutUint32(b[i*4:], v)
	}
	return b
}

// TIFF returns an EXIF TIFF block: IFD0 with Make="Apple" and, if gps, a GPS IFD
// holding GPSLatitudeRef="N" (inline) and GPSLatitude (out of line, 24 bytes).
func TIFF(o binary.ByteOrder, gps bool) []byte {
	var b bytes.Buffer
	if o == binary.LittleEndian {
		b.WriteString("II*\x00")
	} else {
		b.WriteString("MM\x00*")
	}
	u16 := func(v uint16) { binary.Write(&b, o, v) }
	u32 := func(v uint32) { binary.Write(&b, o, v) }
	u32(8)
	n := uint16(1)
	if gps {
		n = 2
	}
	ifd0End := 8 + 2 + 12*uint32(n) + 4
	makeOff := ifd0End
	gpsOff := makeOff + 6
	u16(n)
	u16(0x010F) // Make
	u16(2)
	u32(6)
	u32(makeOff)
	if gps {
		u16(0x8825)
		u16(4)
		u32(1)
		u32(gpsOff)
	}
	u32(0)
	b.WriteString("Apple\x00")
	if gps {
		latOff := gpsOff + 2 + 12*2 + 4
		u16(2)
		u16(0x0001) // GPSLatitudeRef
		u16(2)
		u32(2)
		b.Write([]byte{'N', 0, 0, 0})
		u16(0x0002) // GPSLatitude
		u16(5)
		u32(3)
		u32(latOff)
		u32(0)
		b.Write(LatBytes(o))
	}
	return b.Bytes()
}

func img() image.Image {
	m := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range m.Pix {
		m.Pix[i] = uint8(i)
	}
	m.Set(0, 0, color.White)
	return m
}

// JPEG returns an 8×8 JPEG with tiff spliced in as an APP1 Exif segment.
func JPEG(tiff []byte) []byte {
	var j bytes.Buffer
	jpeg.Encode(&j, img(), nil)
	src := j.Bytes()
	var out bytes.Buffer
	out.Write(src[:2])
	out.Write([]byte{0xFF, 0xE1})
	binary.Write(&out, binary.BigEndian, uint16(2+6+len(tiff)))
	out.WriteString("Exif\x00\x00")
	out.Write(tiff)
	out.Write(src[2:])
	return out.Bytes()
}

// PNG returns an 8×8 PNG with tiff in an eXIf chunk right after IHDR.
func PNG(tiff []byte) []byte {
	var p bytes.Buffer
	png.Encode(&p, img())
	src := p.Bytes()
	ihdrEnd := 8 + 4 + 4 + 13 + 4
	var out bytes.Buffer
	out.Write(src[:ihdrEnd])
	binary.Write(&out, binary.BigEndian, uint32(len(tiff)))
	chunk := append([]byte("eXIf"), tiff...)
	out.Write(chunk)
	binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	out.Write(src[ihdrEnd:])
	return out.Bytes()
}
