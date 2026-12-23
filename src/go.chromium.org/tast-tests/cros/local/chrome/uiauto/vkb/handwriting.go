// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package vkb

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/mouse"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/coords"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

// HandwritingContext represents a context for handwriting.
type HandwritingContext struct {
	VirtualKeyboardContext
	isLongForm bool
}

const longformAddonPath = "/usr/share/chromeos-assets/input_methods/input_tools/addons/longform_release_files/longform_wasm_bootstrap_compiled.js"

// IsLongformHandWritingSupported checks if Longform handwriting is supported for the given IME
// engine ID on the current device.
// The Engine IDs which support the long form can be found in go/cros-vk-longform-enabled-engine-ids
func IsLongformHandWritingSupported(engineID string) bool {
	// Virtual Keyboard probes this bootstrap JS file via fetch() before enabling Longform
	// handwriting (see isLongformAvailable() in http://google3/chrome/inputs/vk/ui/controller.ts).
	// On space-constrained devices built with USE="-ime_addons" (boards inheriting
	// features/2gb-rootfs or features/minimal such as snappy, pyro, sand, reef, hana, and coral),
	// app-i18n/input-tools strips ./input-tools/addons from the image, so Virtual Keyboard always
	// opens Legacy handwriting ("us.hwt") even for supported engine IDs.
	if info, err := os.Stat(longformAddonPath); err != nil || !info.Mode().IsRegular() {
		return false
	}
	switch engineID {
	case "xkb:us::eng",
		"xkb:us:altgr-intl:eng",
		"xkb:us:colemak:eng",
		"xkb:us:dvorak:eng",
		"xkb:us:dvp:eng",
		"xkb:us:intl_pc:eng",
		"xkb:us:intl:eng",
		"xkb:us:workman-intl:eng",
		"xkb:us:workman:eng",
		"xkb:ca:eng:eng",
		"xkb:gb:extd:eng",
		"xkb:gb:dvorak:eng",
		"xkb:za:gb:eng",
		"xkb:pk::eng",
		"xkb:in::eng":
		return true
	default:
		return false
	}
}

// NewHandwritingContext creates a new context for handwriting.
// It relies on the expectLongform parameter to determine which keyboard container to wait for,
// eliminating heuristics and flakiness caused by startup races or offscreen elements.
//
// Note on Multiple Nodes: The accessibility tree may contain multiple nodes with the same ID
// (specifically `htmlId="lfhwt"` sometimes shows multiple matches due to cached or hidden placeholder views).
// This can cause ambiguous finder errors. We use `.First()` on the finders below to avoid these errors.
func (vkbCtx *VirtualKeyboardContext) NewHandwritingContext(ctx context.Context, expectLongform bool) (*HandwritingContext, error) {
	hwCtx := &HandwritingContext{
		VirtualKeyboardContext: *vkbCtx,
		isLongForm:             expectLongform,
	}

	if expectLongform {
		testing.ContextLog(ctx, "Expecting Longform handwriting. Waiting for 'lfhwt' to become visible")
		if err := hwCtx.ui.WaitUntilExists(NodeFinder.Attribute("htmlId", "lfhwt").First())(ctx); err != nil {
			// TODO(b/575745260): Remove this fallback once the Virtual Keyboard cold-start race
			// is fixed. When handwriting is opened directly from the IME shelf menu on a cold
			// start, Virtual Keyboard can intermittently open and stay on Legacy handwriting
			// ("hwt") even on Longform-capable devices. Only check for "hwt" after waiting the
			// full timeout for "lfhwt" so a brief startup flash of "hwt" during normal
			// transitions does not misidentify a Longform session.
			if hwCtx.ui.Exists(NodeFinder.Attribute("htmlId", "hwt").First())(ctx) == nil {
				testing.ContextLog(ctx, "Virtual keyboard settled on Legacy handwriting ('hwt'); falling back to non-longform mode")
				hwCtx.isLongForm = false
				return hwCtx, nil
			}
			return nil, errors.Wrap(err, "failed to wait for longform handwriting canvas to become visible")
		}
	} else {
		testing.ContextLog(ctx, "Expecting Legacy handwriting. Waiting for 'hwt' to become visible")
		if err := hwCtx.ui.WaitUntilExists(NodeFinder.Attribute("htmlId", "hwt").First())(ctx); err != nil {
			return nil, errors.Wrap(err, "failed to wait for legacy handwriting canvas to become visible")
		}
	}

	return hwCtx, nil
}

// Structs required to unmarshal the SVG file.
type svg struct {
	Defs defs `xml:"defs"`
}

type defs struct {
	Paths []path `xml:"path"`
}

type path struct {
	D string `xml:"d,attr"`
}

// readSvg reads the SVG file and populates the corresponding structs.
func readSvg(filePath string) (*svg, error) {
	// Open the file that needs to be read.
	file, err := os.Open(filePath)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to open SVG file at %s", filePath)
	}
	defer file.Close()

	// Populate the svg struct with the data in the SVG file.
	byteValue, err := io.ReadAll(file)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read SVG file")
	}
	svgFile := &svg{}
	if err := xml.Unmarshal(byteValue, svgFile); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal SVG file")
	}

	return svgFile, nil
}

// point is a single coordinate on the canvas.
type point struct {
	x float64
	y float64
}

// toCoordsPoint converts a point in float64 format into a coordinate in int format.
func (p point) toCoordsPoint() coords.Point {
	return coords.Point{X: int(math.Round(p.x)), Y: int(math.Round(p.y))}
}

// linearInterpolation calculates the new point's x and y values using linear interpolation.
func linearInterpolation(p1, p2 point, pointsInBetween, i int) point {
	t := float64(i) / float64(pointsInBetween+1)
	return point{x: (1-t)*p1.x + t*p2.x, y: (1-t)*p1.y + t*p2.y}
}

// stroke contains an array of points that form a stroke.
type stroke struct {
	points []point
}

// newStroke creates a stroke from the path data. If needed, points are interpolated and added
// into the stroke to ensure that it has at least minNumPoints points.
func newStroke(path *path, minNumPoints int) *stroke {
	s := &stroke{}

	// Get the extracted strokes from the path string in the SVG struct.
	extractedStroke := parseStroke(path)

	length := len(extractedStroke.points)
	if length <= 1 || length >= minNumPoints {
		s.points = extractedStroke.points
		return s
	}

	// Quotient and remainder are used to calculate the number of points required in between the original points.
	quotient, remainder := (minNumPoints-length)/(length-1), (minNumPoints-length)%(length-1)

	for i, p := range extractedStroke.points {
		if i != 0 {
			// Get the previous points to calculate the change in x and y values between two points.
			prev := s.points[len(s.points)-1]

			// Define the number of points required in between two points using quotient and remainder.
			pointsInBetween := quotient
			if remainder > 0 {
				pointsInBetween++
				remainder--
			}

			// Append the newly calculated points into points.
			for j := 0; j < pointsInBetween; j++ {
				newP := linearInterpolation(prev, p, pointsInBetween, j+1)
				s.points = append(s.points, newP)
			}
		}
		s.points = append(s.points, p)
	}

	return s
}

// parseStroke transforms the SVG path data from string to a stroke.
func parseStroke(path *path) *stroke {
	s := &stroke{}

	// Convert the path string into an array of points by removing first character which will always
	// be 'M' and splitting the string using 'L'.
	coords := strings.Split(path.D[1:], "L")

	for _, coord := range coords {
		var p point
		fmt.Sscanf(coord, "%f %f", &p.x, &p.y)
		s.points = append(s.points, p)
	}

	return s
}

// strokeGroup contains an array of strokes that form the text that will be drawn into the handwriting input.
type strokeGroup struct {
	width   float64
	height  float64
	strokes []stroke
}

// newStrokeGroup unmarshals the SVG file and returns a strokeGroup with the populated data.
// minPointsPerStroke is the desired minimum number of points per stroke.
// Detailed explanation of the algorithm can be found in go/tast-handwriting-svg-parsing.
func newStrokeGroup(svgFile *svg, minPointsPerStroke int) *strokeGroup {
	sg := &strokeGroup{}

	// Populate the strokeGroup struct with the strokes in the svg struct.
	for _, path := range svgFile.Defs.Paths {
		s := newStroke(&path, minPointsPerStroke)
		if len(s.points) > 0 {
			sg.strokes = append(sg.strokes, *s)
		}
	}

	return sg
}

// getMinMax returns the min x, max x, min y, max y values found within strokeGroup to calculate the
// width and height of the handwriting text.
func getMinMax(sg *strokeGroup) (*point, *point) {
	// Initialise the min points to infinity, and the max points to 0. Max points will never be smaller than 0
	// as negative coordinates are not used when creating SVG files.
	minPoint, maxPoint := &point{math.Inf(1), math.Inf(1)}, &point{0, 0}
	for _, s := range sg.strokes {
		for _, p := range s.points {
			minPoint.x, minPoint.y = math.Min(minPoint.x, p.x), math.Min(minPoint.y, p.y)
			maxPoint.x, maxPoint.y = math.Max(maxPoint.x, p.x), math.Max(maxPoint.y, p.y)
		}
	}

	return minPoint, maxPoint
}

// scale scales the data in the structs to fit into the handwriting input.
func (sg *strokeGroup) scale(canvasLoc coords.Rect) {
	// Get the min and max of x and y points to identify the size of the handwriting.
	minPoint, maxPoint := getMinMax(sg)
	minX, minY := minPoint.x, minPoint.y
	maxX, maxY := maxPoint.x, maxPoint.y

	// Define the SVG file's width and height.
	width := math.Floor(maxX - minX)
	height := math.Ceil(maxY - minY)
	if width <= 0 {
		width = 1.0
	}
	if height <= 0 {
		height = 1.0
	}

	// Initialise the width and height of strokeGroup which will be scaled.
	sg.width = 1.0
	sg.height = height / width

	// A multiplier that scales the points to make the handwriting smaller than the canvas.
	const multiplier = 0.6

	// Scale the width and height of strokeGroup according to the handwriting canvas size.
	scale := math.Min(float64(canvasLoc.Width)/sg.width, float64(canvasLoc.Height)/sg.height) * multiplier
	sg.width *= scale
	sg.height *= scale

	// Initialise offset values for width and height so that the points are within the canvas.
	widthOffset := float64(canvasLoc.Left) + (float64(canvasLoc.Width)-sg.width)/2.0
	heightOffset := float64(canvasLoc.Top) + (float64(canvasLoc.Height)-sg.height)/2.0

	// Process the populated coordinates so that they can be contained with the canvas.
	for i := 0; i < len(sg.strokes); i++ {
		for j := 0; j < len(sg.strokes[i].points); j++ {
			// The coordinates are overwritten by the scaled coordinates.
			sg.strokes[i].points[j].x = (sg.strokes[i].points[j].x-minX)/width*scale + widthOffset
			sg.strokes[i].points[j].y = (sg.strokes[i].points[j].y-minY)/width*scale + heightOffset
		}
	}
}

// minScaledPointDistancePx is the minimum pixel distance between consecutive
// points after scaling strokes onto the canvas. Dense SVGs can otherwise send
// hundreds of sub-pixel mouse moves over CDP, moving <0.25 cm in >500 ms in
// floating mode and tripping Longform's long-press word-selection gesture.
const minScaledPointDistancePx = 4.0

// downsample reduces consecutive points closer than minDist pixels while
// preserving the first and last point of each stroke.
func (sg *strokeGroup) downsample(minDist float64) {
	if minDist <= 0 {
		return
	}
	for i := range sg.strokes {
		pts := sg.strokes[i].points
		if len(pts) <= 2 {
			continue
		}
		kept := make([]point, 0, len(pts))
		kept = append(kept, pts[0])
		last := pts[0]
		for j := 1; j < len(pts)-1; j++ {
			if math.Hypot(pts[j].x-last.x, pts[j].y-last.y) >= minDist {
				kept = append(kept, pts[j])
				last = pts[j]
			}
		}
		kept = append(kept, pts[len(pts)-1])
		sg.strokes[i].points = kept
	}
}

// minStrokeSegmentInterval is the minimum wall-clock interval between
// consecutive pointer moves within a downsampled handwriting stroke. Passing a
// short duration (e.g. 10ms) to mouse.Move does not pace delivery on 60Hz
// displays because AutotestPrivateMouseMoveFunction floors
// duration / frame_interval to 1 instant step (0ms delay). On fast x86_64 CPUs
// (e.g. reven, rex), unpaced downsampled floating-mode strokes finish in
// ~40-80ms total, starving Longform's spring-mass PositionModeler so arches
// collapse and letters split across lines ("hello" -> "hll e o" / "hell o").
// At 4px minimum spacing, 15ms/segment yields ~267px/s (~13x faster than
// Longform's long-press threshold) while adding 0ms overhead on slower ARM/VM
// devices whose mouse.Move RPC already takes >= 15ms.
const minStrokeSegmentInterval = 15 * time.Millisecond

// drawStrokes draws the strokes into the handwriting input.
func drawStrokes(ctx context.Context, tconn *chrome.TestConn, sg *strokeGroup) error {
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 2*time.Second)
	defer cancel()

	pressed := false
	defer func() {
		if pressed {
			if err := mouse.Release(tconn, mouse.LeftButton)(cleanupCtx); err != nil {
				testing.ContextLog(cleanupCtx, "Failed to release mouse button during cleanup: ", err)
			}
		}
	}()

	// Draw the strokes into the handwriting input.
	for _, s := range sg.strokes {
		var lastMove time.Time
		for i, p := range s.points {
			if i > 0 {
				if wait := minStrokeSegmentInterval - time.Since(lastMove); wait > 0 {
					// GoBigSleepLint: Pace stroke segments for Longform's PositionModeler on fast CPUs.
					if err := testing.Sleep(ctx, wait); err != nil {
						return errors.Wrap(err, "failed to pace handwriting stroke")
					}
				}
			}
			lastMove = time.Now()
			if err := mouse.Move(tconn, p.toCoordsPoint(), 0)(ctx); err != nil {
				return errors.Wrap(err, "failed to move mouse")
			}
			// Left mouse button should be pressed on only the first point of every stroke to start the stroke.
			if i == 0 {
				if err := mouse.Press(tconn, mouse.LeftButton)(ctx); err != nil {
					return errors.Wrap(err, "failed to click mouse")
				}
				pressed = true
				lastMove = time.Now()
			}
		}
		// After going through all the points for a single stroke, release the left mouse button.
		if err := mouse.Release(tconn, mouse.LeftButton)(ctx); err != nil {
			return errors.Wrap(err, "failed to release mouse")
		}
		pressed = false
	}

	return nil
}

// resolveCanvasFinder returns the finder for the active handwriting canvas,
// re-detecting if the Virtual Keyboard switched between Legacy ("hwt") and
// Longform ("lfhwt") after NewHandwritingContext (e.g. once handwriting DLC
// finishes installing, b/575745260).
func (hwCtx *HandwritingContext) resolveCanvasFinder(ctx context.Context) *nodewith.Finder {
	longformCanvas := NodeFinder.Role(role.Canvas).First()
	legacyCanvas := NodeFinder.Role(role.Application).First()

	detect := func(ctx context.Context) (*nodewith.Finder, bool) {
		if hwCtx.isLongForm {
			if hwCtx.ui.Exists(longformCanvas)(ctx) == nil {
				return longformCanvas, true
			}
			if hwCtx.ui.Exists(NodeFinder.Attribute("htmlId", "hwt").First())(ctx) == nil {
				testing.ContextLog(ctx, "Handwriting canvas switched to Legacy ('hwt'); updating handwriting context")
				hwCtx.isLongForm = false
				return legacyCanvas, true
			}
			return nil, false
		}

		if hwCtx.ui.Exists(legacyCanvas)(ctx) == nil {
			return legacyCanvas, true
		}
		if hwCtx.ui.Exists(NodeFinder.Attribute("htmlId", "lfhwt").First())(ctx) == nil {
			testing.ContextLog(ctx, "Handwriting canvas switched to Longform ('lfhwt'); updating handwriting context")
			hwCtx.isLongForm = true
			return longformCanvas, true
		}
		return nil, false
	}

	if finder, ok := detect(ctx); ok {
		return finder
	}

	// Neither canvas exists right now (e.g. mid-transition between hwt and
	// lfhwt). Poll briefly for either to appear before falling back.
	var resolved *nodewith.Finder
	_ = testing.Poll(ctx, func(ctx context.Context) error {
		if finder, ok := detect(ctx); ok {
			resolved = finder
			return nil
		}
		return errors.New("handwriting canvas not found yet")
	}, &testing.PollOptions{Timeout: 3 * time.Second, Interval: 200 * time.Millisecond})
	if resolved != nil {
		return resolved
	}
	if hwCtx.isLongForm {
		return longformCanvas
	}
	return legacyCanvas
}

// drawStrokesFromFile returns an action drawing the strokes into the handwriting input.
// It draws a specific number of strokes if numStrokes is a valid number.
// Typically, it draws the whole file when numStrokes = -1 and draws the first stoke
// when numStrokes = 1.
func (hwCtx *HandwritingContext) drawStrokesFromFile(filePath string, numStrokes int) uiauto.Action {
	return func(ctx context.Context) error {
		const minPointsPerStroke = 50

		// Read and unmarshal the SVG file into the corresponding structs.
		svgFile, err := readSvg(filePath)
		if err != nil {
			return errors.Wrap(err, "failed to read data from file")
		}

		// Scan the handwriting file and return a strokeGroup with the populated data.
		sg := newStrokeGroup(svgFile, minPointsPerStroke)

		// Extract a specific number of strokes if numStrokes is valid.
		if numStrokes > 0 && numStrokes <= len(sg.strokes) {
			sg.strokes = sg.strokes[0:numStrokes]
		}

		// Find the handwriting canvas location, re-detecting live hwt/lfhwt swaps.
		hwCanvasFinder := hwCtx.resolveCanvasFinder(ctx)
		loc, err := hwCtx.ui.Location(ctx, hwCanvasFinder)
		if err != nil {
			return errors.Wrapf(err, "failed to get location of %v", hwCanvasFinder)
		}

		// Scale the handwriting data to fit the canvas and downsample dense points.
		sg.scale(*loc)
		sg.downsample(minScaledPointDistancePx)

		// Draw the handwriting into the handwriting input.
		if err := drawStrokes(ctx, hwCtx.tconn, sg); err != nil {
			return errors.Wrap(err, "failed to draw handwriting onto the handwriting input")
		}

		return nil
	}
}

// DrawStrokesFromFile returns an action reading the handwriting file, transforming the points into the correct scale,
// populates the data into the struct, and drawing the strokes into the handwriting input.
func (hwCtx *HandwritingContext) DrawStrokesFromFile(filePath string) uiauto.Action {
	return hwCtx.drawStrokesFromFile(filePath, -1)
}

// DrawFirstStrokeFromFile returns an action reading the handwriting file, transforming the points into the correct scale,
// populates the data into the struct, and drawing the first stroke into the handwriting input.
func (hwCtx *HandwritingContext) DrawFirstStrokeFromFile(filePath string) uiauto.Action {
	return hwCtx.drawStrokesFromFile(filePath, 1)
}

// ClearHandwritingCanvas returns an action that clears the handwriting canvas.
// TODO(b/189277286): Add support to check whether a handwriting canvas is clear for a non-longform canvas.
func (hwCtx *HandwritingContext) ClearHandwritingCanvas() uiauto.Action {
	return func(ctx context.Context) error {
		_ = hwCtx.resolveCanvasFinder(ctx)
		if !hwCtx.isLongForm {
			return hwCtx.TapKey("backspace")(ctx)
		}
		undoKey := KeyFinder.Name("undo")
		waitForBackspaceAction := hwCtx.ui.WithTimeout(2 * time.Second).WaitUntilExists(KeyFinder.Name("backspace"))

		// Wait for the Longform undo key to finish fading in (which can lag
		// behind text appearing in the input field during WASM cold start) and
		// click it until the canvas returns to editing mode (backspace visible).
		// Return an error instead of silently succeeding if undo never appears,
		// so WaitForHandwritingEngineReady retries instead of leaving a warm-up
		// stroke on the canvas.
		if err := hwCtx.ui.WithTimeout(5 * time.Second).WaitForLocation(undoKey)(ctx); err != nil {
			return errors.Wrap(err, "failed waiting for longform undo key")
		}
		return hwCtx.ui.LeftClickUntil(undoKey, waitForBackspaceAction)(ctx)
	}
}

// WaitForHandwritingEngineReady returns an action that waits for the handwriting engine to become ready.
func (hwCtx *HandwritingContext) WaitForHandwritingEngineReady(checkHandwritingEngineReady uiauto.Action) uiauto.Action {
	return uiauto.NamedAction("Wait for handwriting engine ready", func(ctx context.Context) error {
		// Enforce the overall timeout via context because uiauto.Context.WithTimeout
		// does not bound RetrySilently iterations.
		waitCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		return uiauto.RetrySilently(10, checkHandwritingEngineReady)(waitCtx)
	})
}
