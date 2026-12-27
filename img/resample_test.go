package img

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

var (
	red   = color.RGBA{R: 255, A: 255}
	green = color.RGBA{G: 255, A: 255}
	blue  = color.RGBA{B: 255, A: 255}
	white = color.RGBA{R: 255, G: 255, B: 255, A: 255}
)

// quarters is a picture with a different color in each corner, clockwise from
// the top left: red, green, blue, white.
func quarters(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := red
			switch {
			case x >= w/2 && y < h/2:
				c = green
			case x >= w/2:
				c = blue
			case y >= h/2:
				c = white
			}
			m.SetRGBA(x, y, c)
		}
	}
	return m
}

// corners lists the corner colors clockwise from the top left.
func corners(m image.Image) [4]color.RGBA {
	b := m.Bounds()
	at := func(x, y int) color.RGBA {
		return color.RGBAModel.Convert(m.At(x, y)).(color.RGBA)
	}
	return [4]color.RGBA{
		at(b.Min.X, b.Min.Y), at(b.Max.X-1, b.Min.Y),
		at(b.Max.X-1, b.Max.Y-1), at(b.Min.X, b.Max.Y-1),
	}
}

func TestFitSize(t *testing.T) {
	for _, c := range []struct{ w, h, maxW, maxH, wantW, wantH int }{
		{400, 200, 100, 100, 100, 50},
		{200, 400, 100, 100, 50, 100},
		{80, 60, 100, 100, 80, 60}, // never enlarged
		{1000, 2, 100, 100, 100, 1},
		{1, 1, 100, 100, 1, 1},
	} {
		got, err := fit(quarters(c.w, c.h), 1, c.maxW, c.maxH, boxFilter)
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds() != image.Rect(0, 0, c.wantW, c.wantH) {
			t.Errorf("fit %dx%d into %dx%d = %v", c.w, c.h, c.maxW, c.maxH, got.Bounds())
		}
	}
}

func TestFillKeepsTheMiddle(t *testing.T) {
	// A wide picture whose left and right quarters are cut off.
	src := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := range 200 {
		for x := range 400 {
			c := red
			if x >= 100 && x < 300 {
				c = green
			}
			src.SetRGBA(x, y, c)
		}
	}
	for name, f := range map[string]filter{"nearest": nearestFilter, "box": boxFilter, "lanczos": lanczosFilter} {
		got, err := fill(src, 1, 50, 50, f)
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds() != image.Rect(0, 0, 50, 50) {
			t.Errorf("%s: size %v", name, got.Bounds())
		}
		if want := [4]color.RGBA{green, green, green, green}; corners(got) != want {
			t.Errorf("%s: corners %v", name, corners(got))
		}
	}
	// Smaller than asked for: enlarged to cover.
	got, err := fill(quarters(4, 4), 1, 256, 256, nearestFilter)
	if err != nil {
		t.Fatal(err)
	}
	if want := [4]color.RGBA{red, green, blue, white}; got.Bounds().Dx() != 256 || corners(got) != want {
		t.Errorf("enlarged: %v %v", got.Bounds(), corners(got))
	}
}

// Thumbnails average what they shrink: fine stripes turn gray. Taking the
// nearest pixel instead gave jagged edges and moiré.
func TestThumbnailIsSmooth(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 400, 400))
	for i := range src.Pix {
		src.Pix[i] = uint8(255 * (i % 2))
	}
	small, err := fill(src, 1, 50, 50, QualityLow.resampleFilter())
	if err != nil {
		t.Fatal(err)
	}
	for x := range 50 {
		if c := color.GrayModel.Convert(small.At(x, 25)).(color.Gray); c.Y < 126 || c.Y > 129 {
			t.Fatalf("shrunk: %d at %d, want an even gray", c.Y, x)
		}
	}

	// Enlarging blends from one pixel to the next instead of repeating them.
	big, err := fill(quarters(4, 4), 1, 64, 64, QualityLow.resampleFilter())
	if err != nil {
		t.Fatal(err)
	}
	shades := map[color.Color]bool{}
	for x := range 64 {
		shades[big.At(x, 0)] = true
	}
	if len(shades) < 8 {
		t.Errorf("enlarged: %d colors across, want a gradual change", len(shades))
	}
}

// A flat color has to come out exactly as it went in, at any size and in every
// band, and so does transparency.
func TestResampleKeepsFlatColors(t *testing.T) {
	for _, c := range []color.RGBA{{R: 200, G: 100, B: 50, A: 255}, {R: 60, G: 30, B: 10, A: 128}, {}} {
		src := image.NewRGBA(image.Rect(7, 9, 7+123, 9+77)) // not at 0,0
		for i := 0; i < len(src.Pix); i += 4 {
			copy(src.Pix[i:], []uint8{c.R, c.G, c.B, c.A})
		}
		for _, f := range []filter{nearestFilter, boxFilter, lanczosFilter} {
			for _, size := range [][2]int{{10, 10}, {122, 76}, {123, 77}, {300, 200}, {1, 1}} {
				got, err := resample(src, src.Bounds(), size[0], size[1], f)
				if err != nil {
					t.Fatal(err)
				}
				for i := 0; i < len(got.Pix); i += 4 {
					if !bytes.Equal(got.Pix[i:i+4], []uint8{c.R, c.G, c.B, c.A}) {
						t.Fatalf("%v at %v: pixel %d is %v", c, size, i/4, got.Pix[i:i+4])
					}
				}
			}
		}
	}
}

// exifJPEG is a JPEG with an EXIF orientation.
func exifJPEG(t *testing.T, m image.Image, orientation uint16, order binary.AppendByteOrder) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("II*\x00")
	if order.String() == "BigEndian" {
		tiff = []byte("MM\x00*")
	}
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 1)
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3)
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	block := append([]byte("Exif\x00\x00"), tiff...)
	out := []byte{0xff, 0xd8, 0xff, 0xe1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(block)+2))
	out = append(out, block...)
	return append(out, b.Bytes()[2:]...)
}

func TestOrientation(t *testing.T) {
	// Where the corners end up, clockwise from the top left.
	want := map[int][4]color.RGBA{
		0: {red, green, blue, white}, // not a valid value
		1: {red, green, blue, white},
		2: {green, red, white, blue},
		3: {blue, white, red, green},
		4: {white, blue, green, red},
		5: {red, white, blue, green},
		6: {white, red, green, blue},
		7: {blue, green, red, white},
		8: {green, blue, white, red},
		9: {red, green, blue, white}, // not a valid value
	}
	near := func(a, b color.RGBA) bool {
		d := func(x, y uint8) bool { return max(x, y)-min(x, y) < 12 }
		return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
	}
	for o, colors := range want {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			src, got, err := decode(bytes.NewReader(exifJPEG(t, quarters(64, 32), uint16(o), order)))
			if err != nil {
				t.Fatal(err)
			}
			out, err := fit(src, got, 32, 32, boxFilter)
			if err != nil {
				t.Fatal(err)
			}
			size := image.Pt(32, 16)
			if o >= 5 && o <= 8 {
				size = image.Pt(16, 32)
			}
			if out.Bounds().Size() != size {
				t.Errorf("orientation %d %v: size %v", o, order, out.Bounds())
			}
			for i, c := range corners(out) {
				if !near(c, colors[i]) {
					t.Errorf("orientation %d %v: corner %d is %v, want %v", o, order, i, c, colors[i])
				}
			}
		}
	}
}

// Cut-off or senseless EXIF blocks mean "as is", never a panic.
func TestOrientationOfBrokenFiles(t *testing.T) {
	whole := exifJPEG(t, quarters(8, 8), 6, binary.BigEndian)[:60]
	for n := range whole {
		jpegOrientation(whole[:n])
		for _, v := range []byte{0, 0x7f, 0xff} {
			b := bytes.Clone(whole)
			b[n] = v
			jpegOrientation(b)
		}
	}
	if o := jpegOrientation(whole); o != 6 {
		t.Errorf("whole file: %d", o)
	}
}

// CVE-2023-36308: a pixel outside the palette. It used to panic in a goroutine
// of the imaging library, which ends the whole server.
func TestPixelOutsideThePalette(t *testing.T) {
	src := image.NewPaletted(image.Rect(0, 0, 40, 40), color.Palette{red, green})
	if err := checkPalette(src); err != nil {
		t.Errorf("good picture: %v", err)
	}
	src.Pix[777] = 2
	if err := checkPalette(src); !errors.Is(err, errBadPalette) {
		t.Errorf("bad picture: %v", err)
	}
	// And if a picture panics all the same, that's an error too.
	if _, err := fit(src, 1, 10, 10, boxFilter); err == nil {
		t.Error("resized a picture that can't be read")
	}
}

func TestDecodeBrokenPicture(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, quarters(40, 40)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{nil, []byte("hello"), b.Bytes()[:b.Len()/2]} {
		if _, _, err := decode(bytes.NewReader(raw)); err == nil {
			t.Errorf("%d bytes: no error", len(raw))
		}
	}
}

func TestTurnThumbnail(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, quarters(64, 32), &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	if same, err := turnThumbnail(b.Bytes(), 1); err != nil || !bytes.Equal(same, b.Bytes()) {
		t.Errorf("upright: changed (%v)", err)
	}
	turned, err := turnThumbnail(b.Bytes(), 6)
	if err != nil {
		t.Fatal(err)
	}
	m, err := jpeg.Decode(bytes.NewReader(turned))
	if err != nil {
		t.Fatal(err)
	}
	if m.Bounds().Size() != image.Pt(32, 64) {
		t.Errorf("size %v", m.Bounds())
	}
	if c := corners(m); c[1].R < 240 || c[1].G > 15 { // red was top left
		t.Errorf("corners %v", c)
	}
	if _, err := turnThumbnail([]byte("not a picture"), 6); err == nil {
		t.Error("broken thumbnail: no error")
	}
}
