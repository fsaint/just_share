package exifgps

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/fsaint/justshare/internal/exifgps/exiftest"
)

func gpsPointer(t *testing.T, tiff []byte, o binary.ByteOrder) uint32 {
	t.Helper()
	ifd := o.Uint32(tiff[4:])
	n := int(o.Uint16(tiff[ifd:]))
	for i := 0; i < n; i++ {
		e := tiff[int(ifd)+2+12*i:]
		if o.Uint16(e) == 0x8825 {
			return o.Uint32(e[8:])
		}
	}
	t.Fatal("no 0x8825 entry")
	return 0
}

func checkStripped(t *testing.T, in, out []byte, changed bool, o binary.ByteOrder) {
	t.Helper()
	if !changed {
		t.Fatal("changed = false")
	}
	if len(out) != len(in) {
		t.Fatalf("length %d → %d", len(in), len(out))
	}
	if bytes.Contains(out, exiftest.LatBytes(o)) {
		t.Fatal("latitude still present")
	}
	if !bytes.Contains(out, []byte("Apple\x00")) {
		t.Fatal("Make tag lost")
	}
	i := bytes.Index(out, []byte("II*\x00"))
	if o == binary.BigEndian {
		i = bytes.Index(out, []byte("MM\x00*"))
	}
	if p := gpsPointer(t, out[i:], o); p != 0 {
		t.Fatalf("GPS pointer = %d, want 0", p)
	}
}

func TestStripGPSJPEGLittleEndian(t *testing.T) {
	in := exiftest.JPEG(exiftest.TIFF(binary.LittleEndian, true))
	orig := bytes.Clone(in)
	out, changed := Strip(in)
	checkStripped(t, orig, out, changed, binary.LittleEndian)
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal("stripped JPEG does not decode:", err)
	}
	if !bytes.Equal(in, orig) {
		t.Fatal("Strip modified its input")
	}
}

func TestStripGPSJPEGBigEndian(t *testing.T) {
	in := exiftest.JPEG(exiftest.TIFF(binary.BigEndian, true))
	out, changed := Strip(in)
	checkStripped(t, in, out, changed, binary.BigEndian)
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal(err)
	}
}

func TestStripGPSHEICExifItem(t *testing.T) {
	tiff := exiftest.TIFF(binary.BigEndian, true)
	in := append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic\x00\x00\x00\x06Exif\x00\x00"), tiff...)
	in = append(in, []byte("mdat-trailing-bytes")...)
	out, changed := Strip(in)
	checkStripped(t, in, out, changed, binary.BigEndian)
	if !bytes.HasSuffix(out, []byte("mdat-trailing-bytes")) {
		t.Fatal("trailing data changed")
	}
}

func TestStripGPSPNGeXIf(t *testing.T) {
	in := exiftest.PNG(exiftest.TIFF(binary.LittleEndian, true))
	out, changed := Strip(in)
	checkStripped(t, in, out, changed, binary.LittleEndian)
	i := bytes.Index(out, []byte("eXIf"))
	n := binary.BigEndian.Uint32(out[i-4:])
	if crc32.ChecksumIEEE(out[i:i+4+int(n)]) != binary.BigEndian.Uint32(out[i+4+int(n):]) {
		t.Fatal("eXIf CRC not updated")
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal(err)
	}
}

func TestStripGPSXMP(t *testing.T) {
	in := []byte(`<x:xmpmeta><rdf:Description exif:GPSLatitude="33,26.5N" exif:GPSLongitude="70,39.1W" tiff:Make="Apple"/><exif:GPSAltitude>512/1</exif:GPSAltitude></x:xmpmeta>`)
	out, changed := Strip(in)
	if !changed || len(out) != len(in) {
		t.Fatal(changed, len(out), len(in))
	}
	for _, s := range []string{"33,26.5N", "70,39.1W", "512/1"} {
		if bytes.Contains(out, []byte(s)) {
			t.Fatalf("%s still present: %s", s, out)
		}
	}
	if !bytes.Contains(out, []byte(`tiff:Make="Apple"`)) {
		t.Fatal("non-GPS XMP lost")
	}
}

func TestStripGPSNoGPSUnchanged(t *testing.T) {
	in := exiftest.JPEG(exiftest.TIFF(binary.LittleEndian, false))
	out, changed := Strip(in)
	if changed || !bytes.Equal(in, out) {
		t.Fatal("photo without GPS was modified")
	}
}

func TestStripGPSTruncatedExifUnchanged(t *testing.T) {
	tiff := exiftest.TIFF(binary.LittleEndian, true)
	for cut := 0; cut < len(tiff); cut++ {
		in := append([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00"), tiff[:cut]...)
		out, _ := Strip(in)
		if len(out) != len(in) {
			t.Fatalf("cut %d: length changed", cut)
		}
	}
	bad := bytes.Clone(tiff)
	binary.LittleEndian.PutUint32(bad[4:], 0xFFFFFFF0) // IFD0 offset past the end
	in := append([]byte("Exif\x00\x00"), bad...)
	if out, changed := Strip(in); changed || !bytes.Equal(out, in) {
		t.Fatal("bad offset: modified")
	}
}

func FuzzStrip(f *testing.F) {
	f.Add(exiftest.JPEG(exiftest.TIFF(binary.LittleEndian, true)))
	f.Add(exiftest.PNG(exiftest.TIFF(binary.BigEndian, true)))
	f.Add([]byte(`exif:GPSLatitude="1" <exif:GPSAltitude>2</exif:GPSAltitude>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		out, _ := Strip(b)
		if len(out) != len(b) {
			t.Fatal("length changed")
		}
	})
}

func TestStripGPSRawTIFF(t *testing.T) { // .tif, .dng: the file itself is the TIFF
	in := append(exiftest.TIFF(binary.LittleEndian, true), make([]byte, 64)...)
	out, changed := Strip(in)
	checkStripped(t, in, out, changed, binary.LittleEndian)
}

func TestStripGPSWebPExifChunk(t *testing.T) {
	tiff := exiftest.TIFF(binary.LittleEndian, true)
	var b bytes.Buffer
	b.WriteString("RIFF\x00\x00\x00\x00WEBPVP8X")
	binary.Write(&b, binary.LittleEndian, uint32(10))
	b.Write(make([]byte, 10))
	b.WriteString("EXIF")
	binary.Write(&b, binary.LittleEndian, uint32(len(tiff)))
	b.Write(tiff)
	in := b.Bytes()
	out, changed := Strip(in)
	checkStripped(t, in, out, changed, binary.LittleEndian)
}

func TestStripGPSHEICWithoutMarker(t *testing.T) {
	in := append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic\x00\x00\x00\x00"), exiftest.TIFF(binary.BigEndian, true)...)
	out, changed := Strip(in)
	checkStripped(t, in, out, changed, binary.BigEndian)
}

func TestStripGPSXMPVariants(t *testing.T) {
	in := []byte(`<rdf:Description exif:GPSLatitude = "33,26.5N" drone-dji:GpsLongitude="-70.65" tiff:Make="DJI"/>` +
		`<exif:GPSAltitude rdf:parseType="Literal">512/1</exif:GPSAltitude>`)
	out, changed := Strip(in)
	if !changed || len(out) != len(in) {
		t.Fatal(changed)
	}
	for _, s := range []string{"33,26.5N", "-70.65", "512/1"} {
		if bytes.Contains(out, []byte(s)) {
			t.Errorf("%s still present", s)
		}
	}
	if !bytes.Contains(out, []byte(`tiff:Make="DJI"`)) {
		t.Error("non-GPS XMP lost")
	}
}
