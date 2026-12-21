package core

// Windows keeps clipboard pictures as a DIB (a bitmap without its file header): PrintScreen and
// the Snipping Tool put one there, often alongside a "PNG" copy. These turn a DIB into a PNG to
// send, and anything received back into a PNG and a DIB to put on the clipboard. Pure Go, so
// it is tested on any system.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math/bits"
)

const (
	biRGB       = 0
	biBitfields = 3
)

var errDIB = errors.New("this kind of picture can't be read")

// DIBToPNG turns a CF_DIB or CF_DIBV5 into a PNG. 24- and 32-bit pictures are read, which is
// what screenshots and copied pictures are.
func DIBToPNG(dib []byte) ([]byte, error) {
	img, err := decodeDIB(dib)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func decodeDIB(d []byte) (image.Image, error) {
	if len(d) < 40 {
		return nil, errDIB
	}
	le := binary.LittleEndian
	hsize := int(le.Uint32(d[0:]))
	w := int(int32(le.Uint32(d[4:])))
	h := int(int32(le.Uint32(d[8:])))
	bpp := int(le.Uint16(d[14:]))
	comp := le.Uint32(d[16:])
	if hsize < 40 || hsize > len(d) || w <= 0 || h == 0 || w > 30000 || h > 30000 || h < -30000 {
		return nil, errDIB
	}
	topDown := h < 0
	if topDown {
		h = -h
	}
	if bpp != 24 && bpp != 32 || comp != biRGB && comp != biBitfields {
		return nil, errDIB
	}
	off := hsize
	// Masks: in a V4/V5 header they are part of it; after a plain header they follow it.
	rm, gm, bm, am := uint32(0xff0000), uint32(0xff00), uint32(0xff), uint32(0)
	if comp == biBitfields {
		mo := 40
		if hsize == 40 {
			off += 12
		}
		if len(d) < mo+12 {
			return nil, errDIB
		}
		rm, gm, bm = le.Uint32(d[mo:]), le.Uint32(d[mo+4:]), le.Uint32(d[mo+8:])
		if hsize >= 56 {
			am = le.Uint32(d[mo+12:])
		}
	} else if bpp == 32 {
		am = 0xff000000
	}
	if clr := int(le.Uint32(d[32:])); clr > 0 && clr < 1<<16 {
		off += clr * 4 // a colour table a true-colour picture doesn't need
	}
	stride := (w*bpp/8 + 3) &^ 3
	if off+stride*h > len(d) {
		return nil, errDIB
	}
	px := d[off:]
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	anyAlpha := false
	for y := 0; y < h && am != 0; y++ { // many programs leave alpha at 0: then the picture is opaque
		row := px[y*stride:]
		for x := 0; x < w; x++ {
			if le.Uint32(row[x*4:])&am != 0 {
				anyAlpha = true
				break
			}
		}
		if anyAlpha {
			break
		}
	}
	for y := 0; y < h; y++ {
		sy := h - 1 - y
		if topDown {
			sy = y
		}
		row := px[sy*stride:]
		for x := 0; x < w; x++ {
			var c color.NRGBA
			if bpp == 24 {
				c = color.NRGBA{row[x*3+2], row[x*3+1], row[x*3], 255}
			} else {
				v := le.Uint32(row[x*4:])
				c = color.NRGBA{field(v, rm), field(v, gm), field(v, bm), 255}
				if anyAlpha {
					c.A = field(v, am)
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img, nil
}

// field takes one colour out of a pixel by its mask, scaled to 0-255.
func field(v, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	width := bits.OnesCount32(mask)
	x := (v & mask) >> shift
	if width >= 8 {
		return uint8(x >> (width - 8))
	}
	return uint8(x * 255 / (1<<width - 1))
}

// ForClipboard turns a received picture (PNG, JPEG or GIF) into a PNG and a 32-bit DIB, the two
// forms Windows programs paste from.
func ForClipboard(data []byte) (pngData, dib []byte, err error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, errors.New("this picture can't be put on the clipboard; save it instead")
	}
	if format == "png" {
		pngData = data
	} else {
		var b bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
			return nil, nil, err
		}
		pngData = b.Bytes()
	}
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	out := make([]byte, 40+w*h*4)
	le := binary.LittleEndian
	le.PutUint32(out[0:], 40)
	le.PutUint32(out[4:], uint32(w))
	le.PutUint32(out[8:], uint32(h)) // bottom-up, as most programs expect
	le.PutUint16(out[12:], 1)
	le.PutUint16(out[14:], 32)
	le.PutUint32(out[16:], biRGB)
	le.PutUint32(out[20:], uint32(w*h*4))
	for y := 0; y < h; y++ {
		row := out[40+(h-1-y)*w*4:]
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(img.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA)
			// Programs that ignore alpha show transparent parts over white rather than black.
			a := uint32(c.A)
			blend := func(v uint8) byte { return byte((uint32(v)*a + 255*(255-a)) / 255) }
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = blend(c.B), blend(c.G), blend(c.R), 255
		}
	}
	return pngData, out, nil
}

// PictureFile reads one copied picture file (Ctrl+C on a file in File Explorer): PNG, JPEG and
// GIF are sent as they are; a BMP file is a DIB with a 14-byte header in front. Anything else
// (a document, a video, a WebP or HEIC photo) isn't a picture to sync, and ok is false.
func PictureFile(b []byte) (pic, dib []byte, ok bool) {
	switch {
	case IsPicture(b):
		return b, nil, true
	case len(b) > 14+40 && string(b[:2]) == "BM":
		return nil, b[14:], true
	}
	return nil, nil, false
}

// IsPicture says whether b is a PNG, JPEG or GIF, the forms sent as they are.
func IsPicture(b []byte) bool {
	return len(b) > 8 && (string(b[1:4]) == "PNG" || (b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF) || string(b[:4]) == "GIF8")
}
