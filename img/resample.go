package img

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"math"
	"runtime"
	"sync"
)

// Decoding, turning and scaling pictures with the standard library. This
// replaces github.com/disintegration/imaging, which is unmaintained and has an
// unfixed flaw (CVE-2023-36308): a crafted picture panicked in one of its
// goroutines, which ends the whole server.

// errBadPalette means a picture uses colors that its palette doesn't have.
var errBadPalette = errors.New("invalid image: color outside the palette")

// filter is a resampling kernel. A support of 0 means nearest neighbor.
type filter struct {
	support float64
	at      func(x float64) float64
}

var (
	nearestFilter = filter{}
	boxFilter     = filter{support: 0.5, at: func(x float64) float64 {
		if x > -0.5 && x <= 0.5 {
			return 1
		}
		return 0
	}}
	// Only for enlarging, where the box filter would repeat pixels.
	linearFilter = filter{support: 1, at: func(x float64) float64 {
		return max(0, 1-math.Abs(x))
	}}
	lanczosFilter = filter{support: 3, at: func(x float64) float64 {
		x = math.Abs(x)
		if x >= 3 {
			return 0
		}
		return sinc(x) * sinc(x/3)
	}}
)

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// exifSearch is how much of a file is searched for its EXIF orientation: the
// block comes early, and one block holds at most 64 KiB.
const exifSearch = 256 << 10

// decode reads a picture and the EXIF orientation it should be shown in.
func decode(r io.Reader) (image.Image, int, error) {
	br := bufio.NewReaderSize(r, exifSearch)
	head, err := br.Peek(exifSearch)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	orientation := jpegOrientation(head)

	src, _, err := image.Decode(br)
	if err != nil {
		return nil, 0, err
	}
	if err := checkPalette(src); err != nil {
		return nil, 0, err
	}
	return src, orientation, nil
}

// checkPalette rejects a picture whose pixels point past the end of its
// palette: reading such a pixel panics.
func checkPalette(src image.Image) error {
	p, ok := src.(*image.Paletted)
	if !ok || len(p.Palette) > math.MaxUint8 {
		return nil
	}
	for y := p.Rect.Min.Y; y < p.Rect.Max.Y; y++ {
		row := p.Pix[p.PixOffset(p.Rect.Min.X, y):][:p.Rect.Dx()]
		for _, i := range row {
			if int(i) >= len(p.Palette) {
				return errBadPalette
			}
		}
	}
	return nil
}

// jpegOrientation returns the EXIF orientation (1 to 8) given at the start of
// a JPEG file, or 1 (as is) when there is none.
func jpegOrientation(b []byte) int {
	if len(b) < 2 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	b = b[2:]
	for len(b) >= 4 && b[0] == 0xff {
		marker, size := b[1], int(binary.BigEndian.Uint16(b[2:]))
		if marker == 0xff { // padding
			b = b[1:]
			continue
		}
		if marker == 0xda || size < 2 || len(b) < 2+size {
			return 1
		}
		block := b[4 : 2+size]
		if marker == 0xe1 && len(block) > 6 && string(block[:6]) == "Exif\x00\x00" {
			return tiffOrientation(block[6:])
		}
		b = b[2+size:]
	}
	return 1
}

// tiffOrientation finds the orientation tag in the first directory of an EXIF
// block, which is laid out like a TIFF file.
func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	at := uint64(order.Uint32(b[4:]))
	if at+2 > uint64(len(b)) {
		return 1
	}
	b = b[at:]
	count := int(order.Uint16(b))
	for b = b[2:]; count > 0 && len(b) >= 12; count, b = count-1, b[12:] {
		if order.Uint16(b) != 0x0112 {
			continue
		}
		if o := int(order.Uint16(b[8:])); o >= 1 && o <= 8 {
			return o
		}
		return 1
	}
	return 1
}

// fit scales a picture down to fit inside width x height, keeping its shape.
// A picture that fits already keeps its size.
func fit(src image.Image, orientation, width, height int, f filter) (image.Image, error) {
	if orientation >= 5 { // shown on its side
		width, height = height, width
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > width || h > height {
		ratio := float64(w) / float64(h)
		if ratio > float64(width)/float64(height) {
			w, h = width, int(float64(width)/ratio)
		} else {
			w, h = int(float64(height)*ratio), height
		}
	}
	return scaled(src, b, orientation, max(w, 1), max(h, 1), f)
}

// fill scales a picture to cover width x height exactly, cutting off what
// sticks out on either side.
func fill(src image.Image, orientation, width, height int, f filter) (image.Image, error) {
	if orientation >= 5 {
		width, height = height, width
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if float64(w)/float64(h) < float64(width)/float64(height) {
		h = clamp(int(float64(w)*float64(height)/float64(width)+0.5), 1, h)
	} else {
		w = clamp(int(float64(h)*float64(width)/float64(height)+0.5), 1, w)
	}
	at := b.Min.Add(image.Pt((b.Dx()-w)/2, (b.Dy()-h)/2))
	return scaled(src, image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, orientation, width, height, f)
}

func clamp(v, low, high int) int { return max(low, min(v, high)) }

// scaled resizes part of a picture, then turns it the right way up (cheaper
// than turning the full-size picture first).
func scaled(src image.Image, part image.Rectangle, orientation, width, height int, f filter) (image.Image, error) {
	if width <= 0 || height <= 0 || part.Empty() {
		return nil, fmt.Errorf("can't resize %v to %dx%d", part, width, height)
	}
	out, err := resample(src, part, width, height, f)
	if err != nil {
		return nil, err
	}
	return orient(out, orientation), nil
}

// weights says how much each source position adds to one output position.
type weights struct {
	from int
	w    []float32
}

// contributions works out the weights for scaling a line of srcLen to dstLen.
func contributions(srcLen, dstLen int, f filter) []weights {
	ratio := float64(srcLen) / float64(dstLen)
	if ratio < 1 && f.support == boxFilter.support {
		f = linearFilter
	}
	out := make([]weights, dstLen)
	if f.support == 0 || srcLen == dstLen {
		for i := range out {
			out[i] = weights{from: clamp(int((float64(i)+0.5)*ratio), 0, srcLen-1), w: []float32{1}}
		}
		return out
	}
	scale := max(ratio, 1)
	reach := scale * f.support
	for i := range out {
		center := (float64(i)+0.5)*ratio - 0.5
		from := clamp(int(math.Ceil(center-reach)), 0, srcLen-1)
		to := clamp(int(math.Floor(center+reach)), from, srcLen-1)
		w := make([]float32, to-from+1)
		var sum float64
		for j := range w {
			v := f.at((float64(from+j) - center) / scale)
			w[j] = float32(v)
			sum += v
		}
		if sum == 0 { // no source position close enough: take the nearest
			out[i] = weights{from: clamp(int(math.Round(center)), 0, srcLen-1), w: []float32{1}}
			continue
		}
		for j := range w {
			w[j] /= float32(sum)
		}
		out[i] = weights{from: from, w: w}
	}
	return out
}

// resample scales part of a picture. The output is worked out in bands, each
// on its own processor, and the source is read a row at a time so that a huge
// picture isn't copied in memory.
func resample(src image.Image, part image.Rectangle, width, height int, f filter) (*image.RGBA, error) {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	across := contributions(part.Dx(), width, f)
	down := contributions(part.Dy(), height, f)

	bands := clamp(runtime.GOMAXPROCS(0), 1, height)
	errs := make([]error, bands)
	var wg sync.WaitGroup
	for i := range bands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A panic here would end the server, not just this request.
			defer func() {
				if p := recover(); p != nil {
					errs[i] = fmt.Errorf("resizing image: %v", p)
				}
			}()
			resampleRows(out, src, part, across, down, i*height/bands, (i+1)*height/bands)
		}()
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// resampleRows fills the output rows from first up to last.
func resampleRows(out *image.RGBA, src image.Image, part image.Rectangle, across, down []weights, first, last int) {
	line := image.NewRGBA(image.Rect(0, 0, part.Dx(), 1))
	narrow := make([]float32, 4*len(across))
	sums := make([][]float32, last-first)

	next := first // the first output row that isn't finished
	for y := down[first].from; next < last; y++ {
		draw.Draw(line, line.Rect, src, part.Min.Add(image.Pt(0, y)), draw.Src)
		scaleLine(narrow, line.Pix, across)

		for row := next; row < last && down[row].from <= y; row++ {
			i := y - down[row].from
			if i >= len(down[row].w) {
				continue
			}
			sum := sums[row-first]
			if sum == nil {
				sum = make([]float32, len(narrow))
				sums[row-first] = sum
			}
			weight := down[row].w[i]
			for x, v := range narrow {
				sum[x] += v * weight
			}
		}
		for next < last && y >= down[next].from+len(down[next].w)-1 {
			storeRow(out.Pix[next*out.Stride:][:len(narrow)], sums[next-first])
			sums[next-first] = nil
			next++
		}
	}
}

// scaleLine scales one row of RGBA pixels.
func scaleLine(dst []float32, pix []uint8, across []weights) {
	for x, c := range across {
		var r, g, b, a float32
		p := pix[4*c.from:][:4*len(c.w)]
		for j, w := range c.w {
			q := p[4*j : 4*j+4 : 4*j+4]
			r += float32(q[0]) * w
			g += float32(q[1]) * w
			b += float32(q[2]) * w
			a += float32(q[3]) * w
		}
		d := dst[4*x : 4*x+4 : 4*x+4]
		d[0], d[1], d[2], d[3] = r, g, b, a
	}
}

// storeRow rounds a finished row. Colors are stored multiplied by alpha, so
// none may exceed it (Lanczos can overshoot).
func storeRow(dst []uint8, sum []float32) {
	for i := 0; i < len(sum); i += 4 {
		alpha := min(max(sum[i+3]+0.5, 0), 255)
		for c := range 3 {
			dst[i+c] = uint8(min(max(sum[i+c]+0.5, 0), alpha))
		}
		dst[i+3] = uint8(alpha)
	}
}

// orient turns or mirrors a picture as its EXIF orientation asks.
func orient(src *image.RGBA, orientation int) *image.RGBA {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	outW, outH := w, h
	if orientation >= 5 {
		outW, outH = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for y := range outH {
		for x := range outW {
			var sx, sy int
			switch orientation {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // upside down and mirrored
				sx, sy = x, h-1-y
			case 5: // on its side and mirrored
				sx, sy = y, x
			case 6: // needs a quarter turn clockwise
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8: // needs a quarter turn counterclockwise
				sx, sy = w-1-y, x
			}
			copy(out.Pix[out.PixOffset(x, y):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return out
}

// turnThumbnail turns the thumbnail a camera stored in a picture the right way
// up. It's stored as the sensor saw it, like the picture itself.
func turnThumbnail(thm []byte, orientation int) ([]byte, error) {
	if orientation <= 1 {
		return thm, nil
	}
	src, _, err := decode(bytes.NewReader(thm))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	out, err := scaled(src, b, orientation, b.Dx(), b.Dy(), nearestFilter)
	if err != nil {
		return nil, err
	}
	buf := &bytes.Buffer{}
	err = jpeg.Encode(buf, out, &jpeg.Options{Quality: jpegQuality})
	return buf.Bytes(), err
}
