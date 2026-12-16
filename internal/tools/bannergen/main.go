package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"

	"github.com/capstan-operator/capstan/internal/ui/banner"
)

const (
	frameCount = 88
	timeStep   = 0.05
)

var sizes = []renderSize{
	{Cols: 40, Rows: 10, CX: 0.27, CY: 0.57},
	{Cols: 56, Rows: 14, CX: 0.27, CY: 0.57},
	{Cols: 72, Rows: 18, CX: 0.27, CY: 0.57},
	{Cols: 96, Rows: 24, CX: 0.27, CY: 0.57},
	{Cols: 120, Rows: 30, CX: 0.27, CY: 0.57},
}

var chromePaths = []string{
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	"google-chrome",
	"chromium",
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bannergen:", err)
		os.Exit(1)
	}
}

func run() error {
	shaderPath := flag.String("shader", "", "path to the website's ascii-capstan.ts")
	chrome := flag.String("chrome", "", "Chrome or Chromium binary")
	work := flag.String("work", "", "folder for the rendered PNG frames")
	out := flag.String("out", "data.bin", "encoded output file")
	end := flag.Float64("end", 2.4, "scene time of the last frame")
	object := flag.Float64("object", objectGain, "brightness gain before dithering the capstan")
	background := flag.Float64("background", backgroundGain, "brightness gain before dithering water and sky")
	reuse := flag.Bool("reuse", false, "convert the PNG frames already in -work")
	preview := flag.Int("preview", -1, "print this frame and write nothing")
	only := flag.Int("only", 0, "with -preview, the one size in columns (0 for all)")
	flag.Parse()

	if *work == "" {
		return fmt.Errorf("-work is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if !*reuse {
		if err := renderFrames(ctx, *shaderPath, *chrome, *work, *end); err != nil {
			return err
		}
	}

	limits := gains{object: *object, background: *background}
	drawings := make([]banner.Drawing, 0, len(sizes))
	for _, size := range sizes {
		d, err := convertSize(*work, size, frameCount, limits)
		if err != nil {
			return err
		}
		drawings = append(drawings, d)
	}
	if *preview >= 0 {
		for _, d := range drawings {
			if *only == 0 || *only == d.Cols {
				fmt.Println(previewFrame(d, *preview))
			}
		}

		return nil
	}
	data, err := banner.Encode(drawings)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d drawings, %d bytes\n", *out, len(drawings), len(data))

	return nil
}

func renderFrames(ctx context.Context, shaderPath, chrome, work string, end float64) error {
	if shaderPath == "" {
		return fmt.Errorf("-shader is required")
	}
	shader, err := loadShader(shaderPath)
	if err != nil {
		return err
	}
	if chrome == "" {
		chrome = findChrome()
	}
	if chrome == "" {
		return fmt.Errorf("no Chrome or Chromium found, pass -chrome")
	}
	if err := os.RemoveAll(work); err != nil {
		return err
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}

	return render(ctx, chrome, shader, work, renderConfig{
		Sizes:  sizes,
		Frames: frameCount,
		Start:  end - timeStep*(frameCount-1),
		Step:   timeStep,
	})
}

func findChrome() string {
	for _, candidate := range chromePaths {
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}

	return ""
}

func previewFrame(d banner.Drawing, index int) string {
	f := d.Frames[index]
	var b strings.Builder
	for row := range d.Rows {
		dim := false
		for col := range d.Cols {
			cell := row*d.Cols + col
			wantDim := f.Kinds[cell]&banner.KindDim != 0
			if wantDim != dim {
				if wantDim {
					b.WriteString("\x1b[2m")
				} else {
					b.WriteString("\x1b[0m")
				}
				dim = wantDim
			}
			if f.Kinds[cell] == 0 {
				b.WriteByte(' ')
				continue
			}
			b.WriteRune(rune(0x2800 + int(f.Codes[cell])))
		}
		b.WriteString("\x1b[0m\n")
	}

	return b.String()
}
