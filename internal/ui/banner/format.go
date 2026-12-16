package banner

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

const headerSize = 7

const (
	KindDim     = 1
	KindBraille = 2
)

type Frame struct {
	Kinds []byte
	Codes []byte
}

type Anchor struct {
	Row int
	Col int
}

type Drawing struct {
	Rows    int
	Cols    int
	Tagline Anchor
	Version Anchor
	Frames  []Frame
}

func (d Drawing) Validate() error {
	if d.Rows == 0 || d.Cols == 0 || len(d.Frames) == 0 {
		return errors.New("empty drawing")
	}
	for _, a := range []Anchor{d.Tagline, d.Version} {
		if a.Row < 0 || a.Row >= d.Rows || a.Col < 1 || a.Col >= d.Cols {
			return fmt.Errorf("anchor %+v outside the %dx%d drawing", a, d.Cols, d.Rows)
		}
	}
	size := d.Rows * d.Cols
	for i, f := range d.Frames {
		if len(f.Kinds) != size || len(f.Codes) != size {
			return fmt.Errorf("frame %d: want %d cells, got %d kinds and %d codes", i, size, len(f.Kinds), len(f.Codes))
		}
		for cell, kind := range f.Kinds {
			if kind > KindDim|KindBraille || (kind == 0 && f.Codes[cell] != 0) {
				return fmt.Errorf("frame %d cell %d: invalid kind %d with code %d", i, cell, kind, f.Codes[cell])
			}
		}
	}

	return nil
}

func Encode(drawings []Drawing) ([]byte, error) {
	var raw bytes.Buffer
	raw.WriteByte(byte(len(drawings)))
	for _, d := range drawings {
		if err := d.Validate(); err != nil {
			return nil, err
		}
		if d.Rows > 255 || d.Cols > 255 || len(d.Frames) > 255 {
			return nil, errors.New("drawing too large")
		}
		raw.Write([]byte{
			byte(d.Rows), byte(d.Cols), byte(len(d.Frames)),
			byte(d.Tagline.Row), byte(d.Tagline.Col), byte(d.Version.Row), byte(d.Version.Col),
		})
		previous := make([]byte, d.Rows*d.Cols*2)
		for _, f := range d.Frames {
			cells := append(append([]byte{}, f.Kinds...), f.Codes...)
			for i, cell := range cells {
				raw.WriteByte(cell ^ previous[i])
			}
			previous = cells
		}
	}

	var packed bytes.Buffer
	writer, err := zlib.NewWriterLevel(&packed, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(raw.Bytes()); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}

	return packed.Bytes(), nil
}

func Decode(data []byte) ([]Drawing, error) {
	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errors.New("no drawings")
	}
	count, at := int(raw[0]), 1
	drawings := make([]Drawing, 0, count)
	for range count {
		if at+headerSize > len(raw) {
			return nil, errors.New("truncated header")
		}
		d := Drawing{
			Rows:    int(raw[at]),
			Cols:    int(raw[at+1]),
			Tagline: Anchor{Row: int(raw[at+3]), Col: int(raw[at+4])},
			Version: Anchor{Row: int(raw[at+5]), Col: int(raw[at+6])},
		}
		frames := int(raw[at+2])
		at += headerSize
		size := d.Rows * d.Cols
		if at+frames*size*2 > len(raw) {
			return nil, errors.New("truncated frames")
		}
		previous := make([]byte, size*2)
		for range frames {
			cells := make([]byte, size*2)
			for i := range cells {
				cells[i] = raw[at+i] ^ previous[i]
			}
			at += size * 2
			previous = cells
			d.Frames = append(d.Frames, Frame{Kinds: cells[:size], Codes: cells[size:]})
		}
		if err := d.Validate(); err != nil {
			return nil, err
		}
		drawings = append(drawings, d)
	}

	return drawings, nil
}
