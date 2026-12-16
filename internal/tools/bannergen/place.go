package main

import (
	"errors"
	"image"

	"github.com/capstan-operator/capstan/internal/ui/banner"
)

const taglinePercent = 55

func markObject(taken []bool, mask *image.Gray, rows, cols int) {
	for y := range rows * 4 {
		for x := range cols * 2 {
			if mask.GrayAt(x, y).Y > 127 {
				taken[(y/4)*cols+x/2] = true
			}
		}
	}
}

func freeSpan(taken []bool, cols, row, from, to int) bool {
	for col := from; col <= to; col++ {
		if taken[row*cols+col] {
			return false
		}
	}

	return true
}

func placeText(taken []bool, rows, cols int) (tagline, version banner.Anchor, err error) {
	versionCol := cols - banner.VersionWidth - 1
	versionRow := -1
	for row := rows - 1; row >= 0 && versionRow < 0; row-- {
		if versionCol >= 1 && freeSpan(taken, cols, row, versionCol-1, cols-1) {
			versionRow = row
		}
	}
	if versionRow < 0 {
		return tagline, version, errors.New("no free row for the version line")
	}
	version = banner.Anchor{Row: versionRow, Col: versionCol}

	best, bestWidth := -1, 0
	preferred := (versionRow - banner.TaglineRows) / 2
	for row := 0; row+banner.TaglineRows <= versionRow; row++ {
		col := max(freeFrom(taken, cols, row), cols*taglinePercent/100)
		width := cols - col
		closer := best >= 0 && abs(row-preferred) < abs(best-preferred)
		if col >= 1 && (width > bestWidth || width == bestWidth && closer) {
			best, bestWidth = row, width
		}
	}
	if best < 0 {
		return tagline, version, errors.New("no free rows for the tagline")
	}

	return banner.Anchor{Row: best, Col: cols - bestWidth}, version, nil
}

func freeFrom(taken []bool, cols, row int) int {
	col := cols + 1
	for col >= 2 {
		free := true
		for r := row; r < row+banner.TaglineRows; r++ {
			free = free && !taken[r*cols+col-2]
		}
		if !free {
			break
		}
		col--
	}

	return col
}

func abs(n int) int {
	if n < 0 {
		return -n
	}

	return n
}
