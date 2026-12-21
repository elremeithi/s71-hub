package core

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func testPicture() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 5, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 5; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 50), uint8(y * 100), 7, 255})
		}
	}
	return img
}

func samePixels(t *testing.T, pngData []byte, want image.Image) {
	t.Helper()
	got, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != want.Bounds() {
		t.Fatalf("size %v, want %v", got.Bounds(), want.Bounds())
	}
	for y := 0; y < want.Bounds().Dy(); y++ {
		for x := 0; x < want.Bounds().Dx(); x++ {
			a := color.NRGBAModel.Convert(got.At(x, y))
			b := color.NRGBAModel.Convert(want.At(x, y))
			if a != b {
				t.Fatalf("pixel %d,%d = %v, want %v", x, y, a, b)
			}
		}
	}
}

func TestDIBRoundTrip(t *testing.T) {
	pic := testPicture()
	var src bytes.Buffer
	png.Encode(&src, pic)
	pngData, dib, err := ForClipboard(src.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pngData, src.Bytes()) {
		t.Fatal("a PNG should be passed on as it is")
	}
	back, err := DIBToPNG(dib) // 32-bit, bottom-up, alpha 255
	if err != nil {
		t.Fatal(err)
	}
	samePixels(t, back, pic)

	// 24-bit, top-down (negative height), as some programs write.
	w, h := 5, 3
	stride := (w*3 + 3) &^ 3
	d := make([]byte, 40+stride*h)
	le := binary.LittleEndian
	le.PutUint32(d[0:], 40)
	le.PutUint32(d[4:], uint32(w))
	le.PutUint32(d[8:], uint32(int32(-h)))
	le.PutUint16(d[12:], 1)
	le.PutUint16(d[14:], 24)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := pic.NRGBAAt(x, y)
			o := 40 + y*stride + x*3
			d[o], d[o+1], d[o+2] = c.B, c.G, c.R
		}
	}
	if back, err = DIBToPNG(d); err != nil {
		t.Fatal(err)
	}
	samePixels(t, back, pic)

	// 32-bit with masks after the header and alpha all 0 (PrintScreen): opaque.
	d = make([]byte, 40+12+w*h*4)
	le.PutUint32(d[0:], 40)
	le.PutUint32(d[4:], uint32(w))
	le.PutUint32(d[8:], uint32(h))
	le.PutUint16(d[12:], 1)
	le.PutUint16(d[14:], 32)
	le.PutUint32(d[16:], 3)
	le.PutUint32(d[40:], 0xff0000)
	le.PutUint32(d[44:], 0xff00)
	le.PutUint32(d[48:], 0xff)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := pic.NRGBAAt(x, h-1-y)
			o := 52 + (y*w+x)*4
			d[o], d[o+1], d[o+2], d[o+3] = c.B, c.G, c.R, 0
		}
	}
	if back, err = DIBToPNG(d); err != nil {
		t.Fatal(err)
	}
	samePixels(t, back, pic)

	// A JPEG from a phone becomes a PNG for the clipboard.
	var j bytes.Buffer
	jpeg.Encode(&j, pic, nil)
	if p, dib, err := ForClipboard(j.Bytes()); err != nil || !bytes.HasPrefix(p, []byte("\x89PNG")) || len(dib) != 40+w*h*4 {
		t.Fatalf("jpeg: %v", err)
	}
	// Junk is refused, never a crash.
	for _, bad := range [][]byte{nil, make([]byte, 39), d[:60], []byte("not a picture at all, just text")} {
		if _, err := DIBToPNG(bad); err == nil {
			t.Fatal("junk accepted")
		}
	}
	if _, _, err := ForClipboard([]byte("nope")); err == nil {
		t.Fatal("junk accepted")
	}
}

func TestPictureFile(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	var pb bytes.Buffer
	png.Encode(&pb, img)
	if pic, dib, ok := PictureFile(pb.Bytes()); !ok || dib != nil || !bytes.Equal(pic, pb.Bytes()) {
		t.Fatal("a PNG file is sent as it is")
	}
	var jb bytes.Buffer
	jpeg.Encode(&jb, img, nil)
	if _, _, ok := PictureFile(jb.Bytes()); !ok {
		t.Fatal("a JPEG file is a picture")
	}
	_, d, _ := ForClipboard(pb.Bytes())
	bmp := append([]byte("BM"), make([]byte, 12)...)
	if _, dib, ok := PictureFile(append(bmp, d...)); !ok || !bytes.Equal(dib, d) {
		t.Fatal("a BMP file is its DIB")
	}
	if _, _, ok := PictureFile([]byte("%PDF-1.7 a document, not a picture")); ok {
		t.Fatal("a PDF is not a picture")
	}
}
