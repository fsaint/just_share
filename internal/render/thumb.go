package render

import (
	"bytes"
	"errors"
	"encoding/binary"
	"image"
	"image/color"
	_ "image/gif" // register decoders
	"image/jpeg"
	_ "image/png"
	"io"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Decompression-bomb guards: images over either limit are never decoded.
const (
	MaxThumbPixels = 50_000_000
	MaxThumbBytes  = 256 << 20 // estimated decoded size (16-bit PNGs use 8 bytes/pixel)
)

// decodedBytesPerPixel estimates the in-memory size of a decoded pixel.
func decodedBytesPerPixel(m color.Model) int64 {
	switch m {
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.Gray16Model:
		return 2
	case color.GrayModel:
		return 1
	}
	return 4
}

// ErrTooLarge means the image has more than MaxThumbPixels pixels.
var ErrTooLarge = errors.New("image too large to thumbnail")

var thumbable = map[string]bool{"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true}

// CanThumbnail reports whether Thumbnail can decode images of this MIME type.
func CanThumbnail(mime string) bool { return thumbable[mime] }

// Thumbnail decodes r and returns a JPEG (quality 82) at most maxW wide, never upscaled.
// It reads the header first and refuses images over MaxThumbPixels.
func Thumbnail(r io.ReadSeeker, maxW int) (out []byte, w, h int, err error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return nil, 0, 0, err
	}
	px := int64(cfg.Width) * int64(cfg.Height)
	if px > MaxThumbPixels || px*decodedBytesPerPixel(cfg.ColorModel) > MaxThumbBytes {
		return nil, 0, 0, ErrTooLarge
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	head := make([]byte, 128<<10)
	n, _ := io.ReadFull(r, head)
	orient := exifOrientation(head[:n])
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	src, _, err := image.Decode(r)
	if err != nil {
		return nil, 0, 0, err
	}
	b := src.Bounds()
	w, h = b.Dx(), b.Dy() // displayed size
	if orient >= 5 {
		w, h = h, w
	}
	if w > maxW {
		h = max(1, h*maxW/w)
		w = maxW
	}
	sw, sh := w, h // scaled size before orienting
	if orient >= 5 {
		sw, sh = h, w
	}
	scaled := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(scaled, scaled.Bounds(), image.White, image.Point{}, draw.Src) // JPEG has no alpha: flatten onto white
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, b, draw.Over, nil)
	dst := applyOrientation(scaled, orient)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}

// exifOrientation returns the EXIF Orientation (1–8) from the first TIFF block in b, or 1.
func exifOrientation(b []byte) int {
	i := bytes.Index(b, []byte("Exif\x00\x00"))
	if i < 0 {
		return 1
	}
	t := b[i+6:]
	if len(t) < 8 {
		return 1
	}
	var o binary.ByteOrder
	switch string(t[:4]) {
	case "II*\x00":
		o = binary.LittleEndian
	case "MM\x00*":
		o = binary.BigEndian
	default:
		return 1
	}
	ifd := uint64(o.Uint32(t[4:]))
	if ifd+2 > uint64(len(t)) {
		return 1
	}
	n := uint64(o.Uint16(t[ifd:]))
	for k := uint64(0); k < n; k++ {
		e := ifd + 2 + 12*k
		if e+12 > uint64(len(t)) {
			return 1
		}
		if o.Uint16(t[e:]) == 0x0112 && o.Uint16(t[e+2:]) == 3 {
			if v := int(o.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// applyOrientation turns stored pixels into displayed pixels for EXIF orientation o.
func applyOrientation(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := sw, sh
	if o >= 5 {
		dw, dh = sh, sw
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = sw-1-x, y
			case 3:
				dx, dy = sw-1-x, sh-1-y
			case 4:
				dx, dy = x, sh-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = sh-1-y, x
			case 7:
				dx, dy = sh-1-y, sw-1-x
			case 8:
				dx, dy = y, sw-1-x
			}
			dst.SetRGBA(dx, dy, src.RGBAAt(x, y))
		}
	}
	return dst
}
