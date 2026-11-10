package render

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"time"
)

func pngOf(w, h int) []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func TestThumbnailScalesDown(t *testing.T) {
	out, w, h, err := Thumbnail(bytes.NewReader(pngOf(3000, 2000)), 1200)
	if err != nil {
		t.Fatal(err)
	}
	if w != 1200 || h != 800 {
		t.Fatalf("%dx%d, want 1200x800", w, h)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal("not a JPEG:", err)
	}
}

func TestThumbnailNoUpscale(t *testing.T) {
	_, w, h, err := Thumbnail(bytes.NewReader(pngOf(400, 300)), 1200)
	if err != nil || w != 400 || h != 300 {
		t.Fatalf("%dx%d %v, want 400x300", w, h, err)
	}
}

func TestThumbnailRefusesHugeImage(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 17)
	copy(ihdr, "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:], 20000)
	binary.BigEndian.PutUint32(ihdr[8:], 20000)
	ihdr[12], ihdr[13] = 8, 6 // 8-bit RGBA
	binary.Write(&b, binary.BigEndian, uint32(13))
	b.Write(ihdr)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	start := time.Now()
	_, _, _, err := Thumbnail(bytes.NewReader(b.Bytes()), 1200)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("took too long; decoded pixels?")
	}
}

func TestCanThumbnail(t *testing.T) {
	for m, want := range map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
		"image/heic": false, "image/svg+xml": false, "video/mp4": false} {
		if CanThumbnail(m) != want {
			t.Errorf("CanThumbnail(%q) = %v", m, !want)
		}
	}
}

func pngHeader(w, h uint32, depth, colorType byte) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 17)
	copy(ihdr, "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:], w)
	binary.BigEndian.PutUint32(ihdr[8:], h)
	ihdr[12], ihdr[13] = depth, colorType
	binary.Write(&b, binary.BigEndian, uint32(13))
	b.Write(ihdr)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	return b.Bytes()
}

func TestThumbnailRefusesHugeDecodedBytes(t *testing.T) {
	// 7000×7000 16-bit RGBA: 49 MP (under the pixel cap) but ~392 MB decoded.
	_, _, _, err := Thumbnail(bytes.NewReader(pngHeader(7000, 7000, 16, 6)), 1200)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

// jpegWithOrientation returns a w×h JPEG whose top-left 10×10 block is red, tagged with orientation o.
func jpegWithOrientation(w, h int, o uint16) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{0, 0, 255, 255}
			if x < 10 && y < 10 {
				c = color.RGBA{255, 0, 0, 255}
			}
			m.Set(x, y, c)
		}
	}
	var j bytes.Buffer
	jpeg.Encode(&j, m, &jpeg.Options{Quality: 95})
	tiff := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.LittleEndian.PutUint16(tiff[18:], o)
	var out bytes.Buffer
	out.Write(j.Bytes()[:2])
	out.Write([]byte{0xFF, 0xE1})
	binary.Write(&out, binary.BigEndian, uint16(2+6+len(tiff)))
	out.WriteString("Exif\x00\x00")
	out.Write(tiff)
	out.Write(j.Bytes()[2:])
	return out.Bytes()
}

func TestThumbnailAppliesOrientation(t *testing.T) {
	out, w, h, err := Thumbnail(bytes.NewReader(jpegWithOrientation(40, 20, 6)), 1200)
	if err != nil {
		t.Fatal(err)
	}
	if w != 20 || h != 40 {
		t.Fatalf("%dx%d, want 20x40 (rotated 90° CW)", w, h)
	}
	img, _ := jpeg.Decode(bytes.NewReader(out))
	r, _, b, _ := img.At(17, 2).RGBA() // top-left red block lands top-right
	if r < b {
		t.Fatalf("top-right pixel is not red: r=%d b=%d", r>>8, b>>8)
	}
}

func TestThumbnailOrientationScalesDisplayedWidth(t *testing.T) {
	// 3000×1000 stored, displayed 1000×3000 after rotation: fits 1200 wide without scaling.
	_, w, h, err := Thumbnail(bytes.NewReader(jpegWithOrientation(3000, 1000, 8)), 1200)
	if err != nil || w != 1000 || h != 3000 {
		t.Fatalf("%dx%d %v, want 1000x3000", w, h, err)
	}
}
