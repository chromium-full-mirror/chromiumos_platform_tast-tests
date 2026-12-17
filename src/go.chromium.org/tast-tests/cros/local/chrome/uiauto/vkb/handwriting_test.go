// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package vkb

import (
	"math"
	"os"
	"reflect"
	"testing"

	"go.chromium.org/tast-tests/cros/local/coords"
)

func TestNewStrokeGroup(t *testing.T) {
	want := &strokeGroup{
		width:  0.0,
		height: 0.0,
		strokes: []stroke{
			{
				points: []point{
					{
						x: 10.0,
						y: 10.0,
					},
					{
						x: 15.0,
						y: 15.0,
					},
					{
						x: 20.0,
						y: 20.0,
					},
					{
						x: 25.0,
						y: 25.0,
					},
					{
						x: 30.0,
						y: 30.0,
					},
				},
			},
		},
	}

	file, err := os.CreateTemp("", "handwriting_test_")
	if err != nil {
		t.Fatal("TempFile() failed: ", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()

	if _, err := file.Write([]byte(`<svg><defs><path d="M10 10L20 20L30 30"></path></defs></svg>`)); err != nil {
		t.Fatal("Write() failed: ", err)
	}

	svgFile, err := readSvg(file.Name())
	if err != nil {
		t.Fatal("readSvg() failed", err)
	}

	got := newStrokeGroup(svgFile, 5)

	if !reflect.DeepEqual(got, want) {
		t.Errorf("newStrokeGroup() = %+v; want %+v", got, want)
	}
}

func TestScale(t *testing.T) {
	want := &strokeGroup{
		width:  141.0,
		height: 141.0,
		strokes: []stroke{
			{
				points: []point{
					{
						x: 441.5,
						y: 512.0,
					},
					{
						x: 586.025,
						y: 649.475,
					},
				},
			},
		},
	}

	canvasLoc := coords.Rect{
		Left:   97,
		Top:    465,
		Width:  830,
		Height: 235,
	}

	sg := &strokeGroup{
		width:  0.0,
		height: 0.0,
		strokes: []stroke{
			{
				points: []point{
					{
						x: 100.0,
						y: 110.5,
					},
					{
						x: 120.5,
						y: 130.0,
					},
				},
			},
		},
	}

	sg.scale(canvasLoc)

	if !reflect.DeepEqual(sg, want) {
		t.Errorf("scale() = %+v; want %+v", sg, want)
	}
}

func TestScaleVerticalStrokeNoNaN(t *testing.T) {
	sg := &strokeGroup{
		strokes: []stroke{
			{
				points: []point{
					{x: 10.0, y: 0.0},
					{x: 10.0, y: 100.0},
				},
			},
		},
	}
	sg.scale(coords.Rect{Left: 0, Top: 0, Width: 300, Height: 150})
	for _, p := range sg.strokes[0].points {
		if math.IsNaN(p.x) || math.IsInf(p.x, 0) || math.IsNaN(p.y) || math.IsInf(p.y, 0) {
			t.Fatalf("scale() produced non-finite coordinate: %+v", p)
		}
	}
}

func TestNewStrokeEdgeCases(t *testing.T) {
	// Single-point stroke should not divide by zero.
	single := newStroke(&path{D: "M10 20"}, 50)
	if len(single.points) != 1 {
		t.Errorf("newStroke(single) len = %d; want 1", len(single.points))
	}

	// Already-dense stroke should not interpolate extra points.
	dense := newStroke(&path{D: "M0 0L1 1L2 2L3 3L4 4"}, 3)
	if len(dense.points) != 5 {
		t.Errorf("newStroke(dense) len = %d; want 5", len(dense.points))
	}
}

func TestDownsample(t *testing.T) {
	sg := &strokeGroup{
		strokes: []stroke{
			{
				points: []point{
					{x: 0, y: 0},
					{x: 1, y: 0},
					{x: 2, y: 0},
					{x: 4, y: 0},
					{x: 5, y: 0},
					{x: 8, y: 0},
					{x: 9, y: 0},
				},
			},
			{
				// Two-point stroke should remain untouched.
				points: []point{
					{x: 0, y: 0},
					{x: 1, y: 1},
				},
			},
		},
	}

	sg.downsample(4.0)

	want := []stroke{
		{
			points: []point{
				{x: 0, y: 0},
				{x: 4, y: 0},
				{x: 8, y: 0},
				{x: 9, y: 0},
			},
		},
		{
			points: []point{
				{x: 0, y: 0},
				{x: 1, y: 1},
			},
		},
	}
	if !reflect.DeepEqual(sg.strokes, want) {
		t.Errorf("downsample(4.0) = %+v; want %+v", sg.strokes, want)
	}
}
