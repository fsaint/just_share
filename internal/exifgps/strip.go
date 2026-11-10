// Package exifgps removes GPS location from photo metadata in place, keeping
// everything else (camera, date, orientation) and the file's exact length.
//
// It handles every embedded TIFF-structured EXIF block (JPEG APP1, the HEIC/HEIF
// Exif item, WebP EXIF chunks, PNG eXIf chunks, raw TIFF/DNG) and exif:GPS* /
// drone-dji:Gps* fields in XMP text.
// Anything it cannot parse is left alone.
package exifgps

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"regexp"
)

const tagGPSIFD = 0x8825

var (
	tiffMagics = [][]byte{[]byte("II*\x00"), []byte("MM\x00*")}
	pngSig     = []byte("\x89PNG\r\n\x1a\n")
	// exif:GPS* and DJI's drone-dji:Gps* fields, as attributes or elements (with attributes).
	xmpAttr = regexp.MustCompile(`(?:exif|drone-dji):G[Pp][Ss][A-Za-z]+\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	xmpElem = regexp.MustCompile(`<(?:exif|drone-dji):G[Pp][Ss][A-Za-z]+(?:\s[^>]*)?>([^<]*)</`)
)

// Strip returns a copy of b with GPS metadata blanked, and whether anything changed.
// len(out) == len(b) always; when nothing changed, out is b itself.
func Strip(b []byte) (out []byte, changed bool) {
	out = bytes.Clone(b)
	isPNG := bytes.HasPrefix(out, pngSig)
	if isPNG {
		forEachPNGChunk(out, func(typ string, data []byte) {
			if typ == "eXIf" && stripTIFF(data) {
				changed = true
			}
		})
	}
	// Any embedded TIFF header: JPEG APP1 and HEIC (after "Exif\0\0" or not), WebP's
	// EXIF chunk, raw TIFF/DNG at offset 0. stripTIFF only acts on a valid GPS pointer.
	for _, magic := range tiffMagics {
		for i := 0; i < len(out); {
			j := bytes.Index(out[i:], magic)
			if j < 0 {
				break
			}
			if stripTIFF(out[i+j:]) {
				changed = true
			}
			i += j + 1
		}
	}
	if stripXMP(out) {
		changed = true
	}
	if !changed {
		return b, false
	}
	if isPNG {
		fixPNGCRCs(b, out)
	}
	return out, true
}

func typeSize(t uint16) uint64 {
	switch t {
	case 1, 2, 6, 7: // BYTE, ASCII, SBYTE, UNDEFINED
		return 1
	case 3, 8: // SHORT, SSHORT
		return 2
	case 4, 9, 11, 13: // LONG, SLONG, FLOAT, IFD
		return 4
	case 5, 10, 12: // RATIONAL, SRATIONAL, DOUBLE
		return 8
	}
	return 0
}

// stripTIFF blanks the GPS IFD of the TIFF structure starting at t[0]. Offsets
// inside a TIFF are relative to its header, and t may extend past the TIFF's end.
func stripTIFF(t []byte) bool {
	if len(t) < 8 {
		return false
	}
	var o binary.ByteOrder
	switch string(t[:4]) {
	case "II*\x00":
		o = binary.LittleEndian
	case "MM\x00*":
		o = binary.BigEndian
	default:
		return false
	}
	L := uint64(len(t))
	ifd0 := uint64(o.Uint32(t[4:]))
	if ifd0+2 > L {
		return false
	}
	n := uint64(o.Uint16(t[ifd0:]))
	if ifd0+2+12*n > L {
		return false
	}
	var ptr []byte // the 0x8825 entry's value field
	for i := uint64(0); i < n; i++ {
		e := t[ifd0+2+12*i:]
		if o.Uint16(e) == tagGPSIFD {
			ptr = e[8:12]
			break
		}
	}
	if ptr == nil {
		return false
	}
	g := uint64(o.Uint32(ptr))
	if g == 0 || g+2 > L {
		return false
	}
	gn := uint64(o.Uint16(t[g:]))
	if g+2+12*gn > L {
		return false
	}
	for i := uint64(0); i < gn; i++ {
		e := t[g+2+12*i : g+2+12*i+12]
		size := typeSize(o.Uint16(e[2:])) * uint64(o.Uint32(e[4:]))
		if size > 4 {
			if off := uint64(o.Uint32(e[8:])); off+size <= L && off+size >= off {
				clear(t[off : off+size])
			}
		}
		clear(e)
	}
	o.PutUint16(t[g:], 0)
	o.PutUint32(ptr, 0)
	return true
}

func stripXMP(b []byte) bool {
	if !bytes.Contains(b, []byte(":GPS")) && !bytes.Contains(b, []byte(":Gps")) {
		return false
	}
	changed := false
	blank := func(re *regexp.Regexp) {
		for _, m := range re.FindAllSubmatchIndex(b, -1) {
			for k := 2; k+1 < len(m); k += 2 {
				if m[k] >= 0 && m[k+1] > m[k] {
					for i := m[k]; i < m[k+1]; i++ {
						b[i] = ' '
					}
					changed = true
				}
			}
		}
	}
	blank(xmpAttr)
	blank(xmpElem)
	return changed
}

// forEachPNGChunk walks well-formed chunks; data aliases b.
func forEachPNGChunk(b []byte, f func(typ string, data []byte)) {
	for i := len(pngSig); i+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		if n < 0 || i+12+n > len(b) {
			return
		}
		f(string(b[i+4:i+8]), b[i+8:i+8+n])
		i += 12 + n
	}
}

// fixPNGCRCs recomputes the CRC of every chunk whose bytes differ from the original.
func fixPNGCRCs(orig, out []byte) {
	for i := len(pngSig); i+12 <= len(out); {
		n := int(binary.BigEndian.Uint32(out[i:]))
		if n < 0 || i+12+n > len(out) {
			return
		}
		body := out[i+4 : i+8+n]
		if !bytes.Equal(body, orig[i+4:i+8+n]) {
			binary.BigEndian.PutUint32(out[i+8+n:], crc32.ChecksumIEEE(body))
		}
		i += 12 + n
	}
}
